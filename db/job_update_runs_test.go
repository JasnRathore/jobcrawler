package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestJobUpdateRunProgressUsesSupportedTransaction(t *testing.T) {
	conn := sql.OpenDB(readOnlyRejectingConnector{})
	defer conn.Close()
	database := &DB{conn: conn}

	progress, err := database.JobUpdateRunProgress(context.Background(), "run")
	if err != nil {
		t.Fatal(err)
	}
	if progress.Status != "running" || progress.TargetCount != 2 || progress.CompletedCount != 1 || progress.PendingCount != 1 {
		t.Fatalf("progress = %+v, want running run with 1 complete and 1 pending target", progress)
	}
}

func TestRenewJobUpdateRunLeaseHonorsContextWhileWaitingForWriteLock(t *testing.T) {
	database := &DB{}
	database.writeMu.Lock()
	unlocked := make(chan struct{})
	go func() {
		time.Sleep(100 * time.Millisecond)
		database.writeMu.Unlock()
		close(unlocked)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		result <- database.RenewJobUpdateRunLease(ctx, &JobUpdateRun{})
	}()
	var err error
	select {
	case err = <-result:
	case <-unlocked:
		t.Fatal("lease renewal waited for the mutex past its context deadline")
	}
	<-unlocked
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lease renewal error = %v, want context deadline exceeded", err)
	}
}

func TestJobUpdateWritesWaitWhileLeaseRenewalIsPending(t *testing.T) {
	database := &DB{}
	database.leaseRenewalPending.Store(true)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err := database.lockWrite(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("write lock error = %v, want context deadline exceeded", err)
	}
}

func TestLockWriteReturnsWhenContextExpiresWhileMutexIsHeld(t *testing.T) {
	database := &DB{}
	database.writeMu.Lock()
	defer database.writeMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		result <- database.lockWrite(ctx)
	}()

	select {
	case err := <-result:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("write lock error = %v, want context deadline exceeded", err)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("write lock did not return after its context deadline")
	}
}

func TestPriorityWriteLockPrecedesQueuedNormalWrites(t *testing.T) {
	lock := &priorityWriteLock{}
	lock.Lock()
	defer func() {
		lock.mu.Lock()
		locked := lock.locked
		lock.mu.Unlock()
		if locked {
			lock.Unlock()
		}
	}()

	acquired := make(chan string, 2)
	go func() {
		if err := lock.LockContext(context.Background(), false); err != nil {
			return
		}
		acquired <- "normal"
		lock.Unlock()
	}()
	waitForWriteLockState(t, lock, func() bool { return len(lock.normalWait) == 1 })

	go func() {
		if err := lock.LockContext(context.Background(), true); err != nil {
			return
		}
		acquired <- "priority"
		lock.Unlock()
	}()
	waitForWriteLockState(t, lock, func() bool { return len(lock.priorityWait) == 1 })
	lock.Unlock()

	select {
	case first := <-acquired:
		if first != "priority" {
			t.Fatalf("first writer = %q, want priority", first)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("priority writer did not acquire the lock")
	}
	select {
	case second := <-acquired:
		if second != "normal" {
			t.Fatalf("second writer = %q, want normal", second)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("normal writer did not acquire the lock after priority writer released it")
	}
}

func TestPriorityWriteLockDrainsAllWaitersInPriorityThenFIFOOrder(t *testing.T) {
	lock := &priorityWriteLock{}
	lock.Lock()
	defer func() {
		lock.mu.Lock()
		locked := lock.locked
		lock.mu.Unlock()
		if locked {
			lock.Unlock()
		}
	}()

	const normalCount = 4
	const priorityCount = 2
	acquired := make(chan string, normalCount+priorityCount)
	startWaiter := func(name string, priority bool) {
		go func() {
			if err := lock.LockContext(context.Background(), priority); err != nil {
				return
			}
			acquired <- name
			lock.Unlock()
		}()
	}

	for i := 0; i < normalCount; i++ {
		startWaiter(fmt.Sprintf("normal-%d", i), false)
		waitForWriteLockState(t, lock, func() bool {
			return len(lock.normalWait) == i+1
		})
	}
	for i := 0; i < priorityCount; i++ {
		startWaiter(fmt.Sprintf("priority-%d", i), true)
		waitForWriteLockState(t, lock, func() bool {
			return len(lock.priorityWait) == i+1
		})
	}

	lock.Unlock()
	for i := 0; i < priorityCount+normalCount; i++ {
		var got string
		select {
		case got = <-acquired:
		case <-time.After(time.Second):
			lock.mu.Lock()
			normalWaiting, priorityWaiting, held := len(lock.normalWait), len(lock.priorityWait), lock.locked
			lock.mu.Unlock()
			t.Fatalf("waiter %d did not acquire; got %d so far (normal waiting=%d, priority waiting=%d, lock held=%t)",
				i, len(acquired), normalWaiting, priorityWaiting, held)
		}
		want := ""
		if i < priorityCount {
			want = fmt.Sprintf("priority-%d", i)
		} else {
			want = fmt.Sprintf("normal-%d", i-priorityCount)
		}
		if got != want {
			t.Fatalf("waiter %d = %q, want %q", i, got, want)
		}
	}
}

func waitForWriteLockState(t *testing.T, lock *priorityWriteLock, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		lock.mu.Lock()
		ready := condition()
		lock.mu.Unlock()
		if ready {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("write lock did not reach expected waiter state")
}

func TestReplaceProviderJobsAndCompleteTargetBatchesLargeJobSets(t *testing.T) {
	ctx := context.Background()
	database, err := New(ctx, filepath.Join(t.TempDir(), "job-batches.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	target := JobUpdateTarget{Provider: "greenhouse", CompanySlug: "batch-company"}
	run, pending, err := database.BeginOrResumeJobUpdateRun(ctx, []JobUpdateTarget{target})
	if err != nil {
		t.Fatal(err)
	}
	jobs := make([]Job, 85)
	for i := range jobs {
		jobs[i] = Job{JobKey: fmt.Sprintf("job-%03d", i), Title: "Role"}
	}
	jobs[0].Title = "First occurrence"
	jobs[10] = Job{JobKey: jobs[0].JobKey, Title: "Duplicate in batch"}
	jobs[80] = Job{JobKey: jobs[0].JobKey, Title: "Duplicate in later batch"}
	if err := database.ReplaceProviderJobsAndCompleteTarget(ctx, run, pending[0], jobs); err != nil {
		t.Fatal(err)
	}

	var saved int
	if err := database.conn.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM indexed_jobs WHERE provider = ? AND company_slug = ?
	`, target.Provider, target.CompanySlug).Scan(&saved); err != nil {
		t.Fatal(err)
	}
	if saved != len(jobs)-2 {
		t.Fatalf("saved jobs = %d, want %d unique jobs", saved, len(jobs)-2)
	}
	var title string
	if err := database.conn.QueryRowContext(ctx, `
		SELECT title FROM indexed_jobs
		WHERE provider = ? AND company_slug = ? AND job_id = ?
	`, target.Provider, target.CompanySlug, jobs[0].JobKey).Scan(&title); err != nil {
		t.Fatal(err)
	}
	if title != "First occurrence" {
		t.Fatalf("duplicate job title = %q, want first occurrence to win", title)
	}
}

func TestReplaceProviderJobsOnlyFiresIndexTriggersForChangedRows(t *testing.T) {
	ctx := context.Background()
	database, err := New(ctx, filepath.Join(t.TempDir(), "job-ftsuptodate.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	if _, err := database.conn.ExecContext(ctx, `
		CREATE TABLE indexed_jobs_fts(
			rowid INTEGER PRIMARY KEY, title TEXT, company_name TEXT, location_name TEXT
		);
		CREATE TABLE indexed_jobs_fts_events(action TEXT NOT NULL, job_id TEXT NOT NULL);
		CREATE TRIGGER indexed_jobs_fts_insert AFTER INSERT ON indexed_jobs BEGIN
			INSERT OR REPLACE INTO indexed_jobs_fts(rowid, title, company_name, location_name)
			VALUES (new.rowid, new.title, new.company_name, new.location_name);
			INSERT INTO indexed_jobs_fts_events(action, job_id) VALUES ('insert', new.job_id);
		END;
		CREATE TRIGGER indexed_jobs_fts_delete AFTER DELETE ON indexed_jobs BEGIN
			DELETE FROM indexed_jobs_fts WHERE rowid = old.rowid;
			INSERT INTO indexed_jobs_fts_events(action, job_id) VALUES ('delete', old.job_id);
		END;
		CREATE TRIGGER indexed_jobs_fts_update AFTER UPDATE ON indexed_jobs BEGIN
			DELETE FROM indexed_jobs_fts WHERE rowid = old.rowid;
			INSERT INTO indexed_jobs_fts(rowid, title, company_name, location_name)
			VALUES (new.rowid, new.title, new.company_name, new.location_name);
			INSERT INTO indexed_jobs_fts_events(action, job_id)
			VALUES ('delete', old.job_id), ('insert', new.job_id);
		END;
	`); err != nil {
		t.Fatal(err)
	}

	provider, company := "greenhouse", "fts-company"
	initialJobs := make([]Job, 1178)
	for i := range initialJobs {
		initialJobs[i] = Job{
			JobKey: fmt.Sprintf("job-%04d", i),
			Title:  fmt.Sprintf("stable-%04d", i),
		}
	}
	initialJobs[1].Title = "oldword"
	initialJobs[2].Title = "staleonly"
	if err := database.ReplaceProviderJobs(ctx, provider, company, initialJobs); err != nil {
		t.Fatal(err)
	}
	if _, err := database.conn.ExecContext(ctx, "DELETE FROM indexed_jobs_fts_events"); err != nil {
		t.Fatal(err)
	}

	refreshedJobs := make([]Job, 0, len(initialJobs))
	for i, job := range initialJobs {
		if i == 2 {
			continue
		}
		if i == 1 {
			job.Title = "newword"
		}
		refreshedJobs = append(refreshedJobs, job)
	}
	refreshedJobs = append(refreshedJobs, Job{JobKey: "added", Title: "addedword"})
	if err := database.ReplaceProviderJobs(ctx, provider, company, refreshedJobs); err != nil {
		t.Fatal(err)
	}

	var eventCount int
	if err := database.conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM indexed_jobs_fts_events").Scan(&eventCount); err != nil {
		t.Fatal(err)
	}
	if eventCount != 4 {
		t.Fatalf("index trigger events = %d, want 4 (one changed, one removed, one added)", eventCount)
	}

	for _, test := range []struct {
		term string
		want int
	}{
		{term: "stable-0000", want: 1},
		{term: "newword", want: 1},
		{term: "addedword", want: 1},
		{term: "oldword", want: 0},
		{term: "staleonly", want: 0},
	} {
		var count int
		if err := database.conn.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM indexed_jobs_fts WHERE title = ?
		`, test.term).Scan(&count); err != nil {
			t.Fatalf("search trigger-maintained index term %q: %v", test.term, err)
		}
		if count != test.want {
			t.Errorf("index matches for %q = %d, want %d", test.term, count, test.want)
		}
	}
}

func TestSyntheticJobWriteStressPrioritizesFailureProgress(t *testing.T) {
	ctx := context.Background()
	database, err := New(ctx, filepath.Join(t.TempDir(), "write-stress.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	if _, err := database.conn.ExecContext(ctx, `
		CREATE TABLE indexed_jobs_fts(
			rowid INTEGER PRIMARY KEY, title TEXT, company_name TEXT, location_name TEXT
		);
		CREATE TRIGGER indexed_jobs_fts_insert AFTER INSERT ON indexed_jobs BEGIN
			INSERT OR REPLACE INTO indexed_jobs_fts(rowid, title, company_name, location_name)
			VALUES (new.rowid, new.title, new.company_name, new.location_name);
		END;
		CREATE TRIGGER indexed_jobs_fts_delete AFTER DELETE ON indexed_jobs BEGIN
			DELETE FROM indexed_jobs_fts WHERE rowid = old.rowid;
		END;
		CREATE TRIGGER indexed_jobs_fts_update AFTER UPDATE ON indexed_jobs BEGIN
			DELETE FROM indexed_jobs_fts WHERE rowid = old.rowid;
			INSERT INTO indexed_jobs_fts(rowid, title, company_name, location_name)
			VALUES (new.rowid, new.title, new.company_name, new.location_name);
		END;
	`); err != nil {
		t.Fatal(err)
	}

	target := JobUpdateTarget{Provider: "stress", CompanySlug: "failure-target"}
	run, _, err := database.BeginOrResumeJobUpdateRun(ctx, []JobUpdateTarget{target})
	if err != nil {
		t.Fatal(err)
	}
	runSyntheticJobWriteStress(t, ctx, database, run, target, time.Second, 2)
}

func TestRemoteSyntheticJobWriteStressPrioritizesFailureProgress(t *testing.T) {
	if os.Getenv("RUN_REMOTE_WRITE_STRESS") != "1" {
		t.Skip("set RUN_REMOTE_WRITE_STRESS=1 to run against the configured test database")
	}
	if os.Getenv("DB_MODE") != "remote" {
		t.Fatal("remote stress test requires DB_MODE=remote")
	}
	databaseURL := os.Getenv("TURSO_DATABASE_URL")
	if !strings.Contains(strings.ToLower(databaseURL), "testbranch") {
		t.Fatal("refusing remote stress test: TURSO_DATABASE_URL does not identify a testbranch database")
	}
	token := os.Getenv("TURSO_AUTH_TOKEN")
	if databaseURL == "" || token == "" {
		t.Fatal("remote stress test requires TURSO_DATABASE_URL and TURSO_AUTH_TOKEN")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	database, err := NewRemote(ctx, databaseURL, token)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	var triggerCount int
	if err := database.conn.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM sqlite_master
		WHERE type = 'trigger' AND tbl_name = 'indexed_jobs'
			AND name IN ('indexed_jobs_fts_insert', 'indexed_jobs_fts_delete', 'indexed_jobs_fts_update')
	`).Scan(&triggerCount); err != nil {
		t.Fatal(err)
	}
	if triggerCount != 3 {
		t.Fatalf("remote test database has %d indexed_jobs FTS triggers, want 3; no stress writes performed", triggerCount)
	}
	if err := cleanAbandonedRemoteStressMetadata(ctx, database); err != nil {
		t.Fatal(err)
	}
	runID, err := randomID()
	if err != nil {
		t.Fatal(err)
	}
	ownerToken, err := randomID()
	if err != nil {
		t.Fatal(err)
	}
	target := JobUpdateTarget{Provider: "stress", CompanySlug: "write-stress-" + runID}
	run := &JobUpdateRun{ID: runID, OwnerToken: ownerToken, FencingToken: 1}
	tx, err := database.conn.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO job_update_runs (
			run_id, active_slot, status, target_count, owner_token, fencing_token, lease_expires_at
		) VALUES (?, NULL, 'running', 1, ?, 1, CAST(strftime('%s', 'now') AS INTEGER) + 600)
	`, run.ID, run.OwnerToken); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO job_update_targets (run_id, ordinal, provider, company_slug, status)
		VALUES (?, 0, ?, ?, 'pending')
	`, run.ID, target.Provider, target.CompanySlug); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanupCtx, cancelCleanup := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancelCleanup()
		cleanupTx, err := database.conn.BeginTx(cleanupCtx, nil)
		if err == nil {
			_, err = cleanupTx.ExecContext(cleanupCtx, "DELETE FROM job_update_targets WHERE run_id = ?", run.ID)
			if err == nil {
				_, err = cleanupTx.ExecContext(cleanupCtx, "DELETE FROM job_update_runs WHERE run_id = ?", run.ID)
			}
			if err == nil {
				err = cleanupTx.Commit()
			} else {
				_ = cleanupTx.Rollback()
			}
		}
		if err != nil {
			t.Errorf("clean up remote stress metadata: %v", err)
		}
	}()

	runSyntheticJobWriteStress(t, ctx, database, run, target, 20*time.Second, 18)
}

func cleanAbandonedRemoteStressMetadata(ctx context.Context, database *DB) error {
	rows, err := database.conn.QueryContext(ctx, `
		SELECT DISTINCT run_id, company_slug FROM job_update_targets
		WHERE provider = 'stress' AND company_slug LIKE 'write-stress-%'
	`)
	if err != nil {
		return fmt.Errorf("find prior synthetic stress metadata: %w", err)
	}
	type stressMetadata struct {
		runID       string
		companySlug string
	}
	var stale []stressMetadata
	for rows.Next() {
		var metadata stressMetadata
		if err := rows.Scan(&metadata.runID, &metadata.companySlug); err != nil {
			rows.Close()
			return fmt.Errorf("read prior synthetic stress metadata: %w", err)
		}
		stale = append(stale, metadata)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate prior synthetic stress metadata: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close prior synthetic stress metadata: %w", err)
	}

	for _, metadata := range stale {
		var jobCount, indexCount int
		if err := database.conn.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM indexed_jobs WHERE provider = 'stress' AND company_slug LIKE ?
		`, metadata.companySlug+"%").Scan(&jobCount); err != nil {
			return fmt.Errorf("check prior synthetic stress jobs: %w", err)
		}
		if err := database.conn.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM indexed_jobs_fts WHERE title LIKE ?
		`, "Synthetic stress "+metadata.runID+" role %").Scan(&indexCount); err != nil {
			return fmt.Errorf("check prior synthetic stress index rows: %w", err)
		}
		if jobCount != 0 || indexCount != 0 {
			return fmt.Errorf("found abandoned stress metadata with %d job rows and %d index rows; refusing to remove it", jobCount, indexCount)
		}

		tx, err := database.conn.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin abandoned stress metadata cleanup: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM job_update_targets WHERE run_id = ?", metadata.runID); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("delete abandoned stress targets: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM job_update_runs WHERE run_id = ?", metadata.runID); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("delete abandoned stress run: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit abandoned stress metadata cleanup: %w", err)
		}
	}
	return nil
}

func runSyntheticJobWriteStress(
	t *testing.T,
	ctx context.Context,
	database *DB,
	run *JobUpdateRun,
	target JobUpdateTarget,
	failureTimeout time.Duration,
	writerCount int,
) {
	t.Helper()
	const jobsPerWriter = 1178
	stressStarted := time.Now()
	const syntheticInsert = `
		WITH RECURSIVE synthetic_jobs(i) AS (
			SELECT 0
			UNION ALL
			SELECT i + 1 FROM synthetic_jobs WHERE i + 1 < ?
		)
		INSERT INTO indexed_jobs (
			provider, company_slug, job_id, title, company_name, location_name,
			location_json, details_url, apply_url, updated_at, first_published,
			employment_type, workplace_type, department, education, experience,
			description, attributes_json
		)
		SELECT 'stress', ?, 'job-' || printf('%04d', i), 'Synthetic stress ' || ? || ' role ' || i,
			'Synthetic company', 'Synthetic location', '', '', '', '', '', '',
			'', '', '', '', '', '{}'
		FROM synthetic_jobs
	`

	firstWriteReady := make(chan struct{})
	releaseFirstWrite := make(chan struct{})
	var releaseFirstOnce sync.Once
	releaseFirst := func() {
		releaseFirstOnce.Do(func() { close(releaseFirstWrite) })
	}
	firstWriterErr := make(chan error, 1)
	go func() {
		if err := database.lockWrite(ctx); err != nil {
			firstWriterErr <- fmt.Errorf("acquire synthetic writer: %w", err)
			return
		}
		defer database.writeMu.Unlock()

		tx, err := database.conn.BeginTx(ctx, nil)
		if err != nil {
			firstWriterErr <- fmt.Errorf("begin synthetic writer: %w", err)
			return
		}
		result, err := tx.ExecContext(ctx, syntheticInsert, jobsPerWriter, target.CompanySlug, run.ID)
		if err != nil {
			_ = tx.Rollback()
			firstWriterErr <- fmt.Errorf("write synthetic jobs: %w", err)
			return
		}
		rowsWritten, err := result.RowsAffected()
		if err != nil {
			_ = tx.Rollback()
			firstWriterErr <- fmt.Errorf("count synthetic job rows: %w", err)
			return
		}
		if rowsWritten != jobsPerWriter {
			_ = tx.Rollback()
			firstWriterErr <- fmt.Errorf("synthetic job rows = %d, want %d", rowsWritten, jobsPerWriter)
			return
		}
		var indexedRows int
		if err := tx.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM indexed_jobs_fts WHERE title LIKE ?
		`, "Synthetic stress "+run.ID+" role %").Scan(&indexedRows); err != nil {
			_ = tx.Rollback()
			firstWriterErr <- fmt.Errorf("verify trigger-indexed synthetic jobs: %w", err)
			return
		}
		if indexedRows != jobsPerWriter {
			_ = tx.Rollback()
			firstWriterErr <- fmt.Errorf("trigger-indexed synthetic rows = %d, want %d", indexedRows, jobsPerWriter)
			return
		}
		close(firstWriteReady)
		<-releaseFirstWrite
		if err := tx.Rollback(); err != nil {
			firstWriterErr <- fmt.Errorf("rollback synthetic writer: %w", err)
			return
		}
		firstWriterErr <- nil
	}()
	defer releaseFirst()
	select {
	case <-firstWriteReady:
	case <-time.After(60 * time.Second):
		t.Fatal("first synthetic writer did not reach its rollback barrier")
	}

	queuedCtx, cancelQueued := context.WithCancel(ctx)
	var writers sync.WaitGroup
	writerErrors := make(chan error, writerCount-1)
	defer func() {
		releaseFirst()
		cancelQueued()
		writers.Wait()
	}()
	for i := 1; i < writerCount; i++ {
		writerIndex := i
		writers.Add(1)
		go func() {
			defer writers.Done()
			if err := database.lockWrite(queuedCtx); err != nil {
				if !errors.Is(err, context.Canceled) {
					writerErrors <- fmt.Errorf("acquire synthetic writer %d: %w", writerIndex, err)
				}
				return
			}
			defer database.writeMu.Unlock()

			writerStarted := time.Now()
			writerCtx, cancelWriter := context.WithTimeout(queuedCtx, time.Minute)
			defer cancelWriter()
			tx, err := database.conn.BeginTx(writerCtx, nil)
			if err != nil {
				writerErrors <- fmt.Errorf("begin synthetic writer %d: %w", writerIndex, err)
				return
			}
			companySlug := fmt.Sprintf("%s-queued-%02d", target.CompanySlug, writerIndex)
			result, err := tx.ExecContext(writerCtx, syntheticInsert, jobsPerWriter, companySlug, run.ID)
			if err != nil {
				_ = tx.Rollback()
				writerErrors <- fmt.Errorf("write synthetic jobs %d: %w", writerIndex, err)
				return
			}
			rowsWritten, err := result.RowsAffected()
			if err != nil {
				_ = tx.Rollback()
				writerErrors <- fmt.Errorf("count synthetic jobs %d: %w", writerIndex, err)
				return
			}
			if rowsWritten != jobsPerWriter {
				_ = tx.Rollback()
				writerErrors <- fmt.Errorf("synthetic writer %d inserted %d rows, want %d", writerIndex, rowsWritten, jobsPerWriter)
				return
			}
			var indexedRows int
			if err := tx.QueryRowContext(writerCtx, `
				SELECT COUNT(*) FROM indexed_jobs_fts WHERE title LIKE ?
			`, "Synthetic stress "+run.ID+" role %").Scan(&indexedRows); err != nil {
				_ = tx.Rollback()
				writerErrors <- fmt.Errorf("verify trigger index for writer %d: %w", writerIndex, err)
				return
			}
			if indexedRows != jobsPerWriter {
				_ = tx.Rollback()
				writerErrors <- fmt.Errorf("synthetic writer %d trigger-indexed %d rows, want %d", writerIndex, indexedRows, jobsPerWriter)
				return
			}
			if err := tx.Rollback(); err != nil {
				writerErrors <- fmt.Errorf("rollback synthetic writer %d: %w", writerIndex, err)
				return
			}
			t.Logf("synthetic writer %d rolled back %d jobs in %s", writerIndex, jobsPerWriter, time.Since(writerStarted))
		}()
	}
	waitForWriteLockState(t, &database.writeMu, func() bool {
		return len(database.writeMu.normalWait) == writerCount-1
	})

	failureCtx, cancelFailure := context.WithTimeout(ctx, failureTimeout)
	defer cancelFailure()
	failureResult := make(chan error, 1)
	failureStarted := time.Now()
	go func() {
		failureResult <- database.RecordJobUpdateTargetFailure(failureCtx, run, target, "synthetic provider failure")
	}()
	waitForWriteLockState(t, &database.writeMu, func() bool {
		return len(database.writeMu.priorityWait) == 1
	})
	releaseFirst()

	failureErr := <-failureResult
	failureWait := time.Since(failureStarted)
	if failureErr != nil {
		t.Fatalf("record failure behind %d queued writes: %v", writerCount-1, failureErr)
	}
	if failureWait >= failureTimeout {
		t.Fatalf("priority failure write waited %s; want less than its %s deadline", failureWait, failureTimeout)
	}
	t.Logf("failure-progress write completed in %s with %d normal writers queued", failureWait, writerCount-1)
	select {
	case err := <-firstWriterErr:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("synthetic writer did not roll back")
	}
	writers.Wait()

	cancelQueued()
	close(writerErrors)
	for err := range writerErrors {
		if err != nil {
			t.Error(err)
		}
	}
	t.Logf("all %d rollback-only transactions × %d jobs drained in %s",
		writerCount, jobsPerWriter, time.Since(stressStarted))

	var committedJobs, indexedJobs int
	if err := database.conn.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM indexed_jobs
		WHERE provider = ? AND company_slug LIKE ?
	`, target.Provider, target.CompanySlug+"%").Scan(&committedJobs); err != nil {
		t.Fatal(err)
	}
	if err := database.conn.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM indexed_jobs_fts WHERE title LIKE ?
	`, "Synthetic stress "+run.ID+" role %").Scan(&indexedJobs); err != nil {
		t.Fatal(err)
	}
	if committedJobs != 0 || indexedJobs != 0 {
		t.Fatalf("rollback-only stress left %d job rows and %d index rows", committedJobs, indexedJobs)
	}

	var recordedCategory string
	if err := database.conn.QueryRowContext(ctx, `
		SELECT last_error FROM job_update_targets
		WHERE run_id = ? AND provider = ? AND company_slug = ?
	`, run.ID, target.Provider, target.CompanySlug).Scan(&recordedCategory); err != nil {
		t.Fatal(err)
	}
	if recordedCategory != "synthetic provider failure" {
		t.Fatalf("recorded failure category = %q, want synthetic provider failure", recordedCategory)
	}
}

type readOnlyRejectingConnector struct{}

func (readOnlyRejectingConnector) Connect(context.Context) (driver.Conn, error) {
	return readOnlyRejectingConn{}, nil
}

func (readOnlyRejectingConnector) Driver() driver.Driver {
	return readOnlyRejectingDriver{}
}

type readOnlyRejectingDriver struct{}

func (readOnlyRejectingDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("direct Open is not supported")
}

type readOnlyRejectingConn struct{}

func (readOnlyRejectingConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("prepared statements are not supported")
}

func (readOnlyRejectingConn) Close() error { return nil }

func (readOnlyRejectingConn) Begin() (driver.Tx, error) {
	return readOnlyRejectingTx{}, nil
}

func (readOnlyRejectingConn) BeginTx(_ context.Context, options driver.TxOptions) (driver.Tx, error) {
	if options.ReadOnly {
		return nil, errors.New("read only transactions are not supported")
	}
	return readOnlyRejectingTx{}, nil
}

func (readOnlyRejectingConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(query, "FROM job_update_runs WHERE run_id") {
		return &progressRows{
			columns: []string{"status", "owner_token", "fencing_token", "target_count", "stop_provider", "stop_status", "stop_reason", "retry_after_at"},
			values:  [][]driver.Value{{"running", "owner", int64(1), int64(2), "", int64(0), "", int64(0)}},
		}, nil
	}
	if strings.Contains(query, "FROM job_update_targets WHERE run_id") {
		return &progressRows{
			columns: []string{"completed_count", "pending_count", "failed_count", "gone_count"},
			values:  [][]driver.Value{{int64(1), int64(1), int64(0), int64(0)}},
		}, nil
	}
	return nil, errors.New("unexpected progress query")
}

type readOnlyRejectingTx struct{}

func (readOnlyRejectingTx) Commit() error   { return nil }
func (readOnlyRejectingTx) Rollback() error { return nil }

type progressRows struct {
	columns []string
	values  [][]driver.Value
	index   int
}

func (r *progressRows) Columns() []string { return r.columns }
func (r *progressRows) Close() error      { return nil }

func (r *progressRows) Next(destination []driver.Value) error {
	if r.index >= len(r.values) {
		return io.EOF
	}
	copy(destination, r.values[r.index])
	r.index++
	return nil
}

func TestExpiredJobUpdateOwnerIsFencedOnTakeover(t *testing.T) {
	ctx := context.Background()
	database, err := New(ctx, filepath.Join(t.TempDir(), "lease.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	target := JobUpdateTarget{Provider: "greenhouse", CompanySlug: "company"}
	firstOwner, pending, err := database.BeginOrResumeJobUpdateRun(ctx, []JobUpdateTarget{target})
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 {
		t.Fatalf("initial pending targets = %+v, want one", pending)
	}
	if _, err := database.conn.ExecContext(ctx, `
		UPDATE job_update_runs
		SET lease_expires_at = CAST(strftime('%s', 'now') AS INTEGER) - 1
		WHERE run_id = ?
	`, firstOwner.ID); err != nil {
		t.Fatal(err)
	}

	secondOwner, pending, err := database.BeginOrResumeJobUpdateRun(ctx, []JobUpdateTarget{target})
	if err != nil {
		t.Fatal(err)
	}
	if secondOwner.ID != firstOwner.ID || secondOwner.FencingToken != firstOwner.FencingToken+1 || !secondOwner.Resumed {
		t.Fatalf("takeover = %+v, first owner %+v", secondOwner, firstOwner)
	}
	if err := database.ReplaceProviderJobsAndCompleteTarget(ctx, firstOwner, target, []Job{{JobKey: "stale"}}); !errors.Is(err, ErrJobUpdateRunOwnershipLost) {
		t.Fatalf("stale owner write error = %v, want ownership-lost error", err)
	}
	if err := database.ReplaceProviderJobsAndCompleteTarget(ctx, secondOwner, pending[0], []Job{{JobKey: "current"}}); err != nil {
		t.Fatalf("current owner could not commit target: %v", err)
	}
}

func TestMarkJobUpdateTargetGoneCompletesRunAndHidesCompany(t *testing.T) {
	ctx := context.Background()
	database, err := New(ctx, filepath.Join(t.TempDir(), "gone.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	for _, slug := range []string{"dead", "alive"} {
		if err := database.AddCompanyForProvider(ctx, "greenhouse", slug); err != nil {
			t.Fatal(err)
		}
	}

	run, pending, err := database.BeginOrResumeJobUpdateRun(ctx, []JobUpdateTarget{
		{Provider: "greenhouse", CompanySlug: "dead"},
		{Provider: "greenhouse", CompanySlug: "alive"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 2 {
		t.Fatalf("pending targets = %+v, want both", pending)
	}
	targets := map[string]JobUpdateTarget{}
	for _, target := range pending {
		targets[target.CompanySlug] = target
	}

	if err := database.MarkJobUpdateTargetGone(ctx, run, targets["dead"], "company not found"); err != nil {
		t.Fatal(err)
	}
	progress, err := database.JobUpdateRunProgress(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if progress.GoneCount != 1 || progress.PendingCount != 1 || progress.FailedCount != 0 {
		t.Fatalf("progress = %+v, want 1 gone, 1 pending, 0 failed", progress)
	}

	companies, err := database.CompaniesForProvider(ctx, "greenhouse")
	if err != nil {
		t.Fatal(err)
	}
	if len(companies) != 1 || companies[0] != "alive" {
		t.Fatalf("active companies = %v, want [alive]", companies)
	}

	if err := database.ReplaceProviderJobsAndCompleteTarget(ctx, run, targets["alive"], []Job{{JobKey: "job-1"}}); err != nil {
		t.Fatal(err)
	}
	if err := database.CompleteJobUpdateRun(ctx, run); err != nil {
		t.Fatalf("complete run with a gone target: %v", err)
	}

	if err := database.AddCompanyForProvider(ctx, "greenhouse", "dead"); err != nil {
		t.Fatal(err)
	}
	companies, err = database.CompaniesForProvider(ctx, "greenhouse")
	if err != nil {
		t.Fatal(err)
	}
	if len(companies) != 2 {
		t.Fatalf("companies after rediscovery = %v, want dead and alive", companies)
	}
}

func TestProviderCompaniesGoneAtMigrationIsIdempotent(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "gone-migration.db")

	raw, err := sql.Open("turso", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(ctx, `
		CREATE TABLE provider_companies (
			provider TEXT NOT NULL,
			name TEXT NOT NULL,
			PRIMARY KEY (provider, name)
		);
		INSERT INTO provider_companies(provider, name) VALUES ('lever', 'existing');
	`); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	for attempt := 1; attempt <= 2; attempt++ {
		database, err := New(ctx, path)
		if err != nil {
			t.Fatalf("open attempt %d: %v", attempt, err)
		}
		var goneAt string
		if err := database.conn.QueryRowContext(ctx,
			"SELECT gone_at FROM provider_companies WHERE provider = 'lever' AND name = 'existing'",
		).Scan(&goneAt); err != nil {
			database.Close()
			t.Fatalf("gone_at column on attempt %d: %v", attempt, err)
		}
		if goneAt != "" {
			database.Close()
			t.Fatalf("existing company gone_at = %q on attempt %d, want empty", goneAt, attempt)
		}
		companies, err := database.CompaniesForProvider(ctx, "lever")
		if err != nil {
			database.Close()
			t.Fatal(err)
		}
		if len(companies) != 1 || companies[0] != "existing" {
			database.Close()
			t.Fatalf("active companies on attempt %d = %v, want [existing]", attempt, companies)
		}
		if err := database.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestJobUpdateRunMigrationAddsTablesToExistingDatabase(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	database, err := New(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := database.AddCompanyForProvider(ctx, "greenhouse", "existing-company"); err != nil {
		t.Fatal(err)
	}
	if _, err := database.conn.ExecContext(ctx, `
		DROP TABLE job_update_targets;
		DROP TABLE job_update_runs;
		DROP TABLE schema_migrations;
	`); err != nil {
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}

	migrated, err := New(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	companies, err := migrated.CompaniesForProvider(ctx, "greenhouse")
	if err != nil {
		t.Fatal(err)
	}
	if len(companies) != 1 || companies[0] != "existing-company" {
		t.Fatalf("companies after migration = %v, want existing company preserved", companies)
	}
	var migrationCount int
	if err := migrated.conn.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM schema_migrations WHERE version = 1
	`).Scan(&migrationCount); err != nil {
		t.Fatal(err)
	}
	if migrationCount != 1 {
		t.Fatalf("job update migration count = %d, want one", migrationCount)
	}
}
