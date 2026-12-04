package db

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func TestReplaceDatabaseContentsReplacesLocalRows(t *testing.T) {
	ctx := context.Background()
	source, err := New(ctx, filepath.Join(t.TempDir(), "remote.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()

	destination, err := New(ctx, filepath.Join(t.TempDir(), "local.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer destination.Close()

	if _, err := source.conn.ExecContext(ctx, `INSERT INTO provider_companies(provider, name) VALUES ('lever', 'remote-company')`); err != nil {
		t.Fatal(err)
	}
	if _, err := destination.conn.ExecContext(ctx, `INSERT INTO provider_companies(provider, name) VALUES ('greenhouse', 'stale-company')`); err != nil {
		t.Fatal(err)
	}
	if err := source.ReplaceProviderJobs(ctx, "lever", "remote-company", []Job{
		{JobKey: "remote-job", Title: "Remote role", CompanyName: "Remote Co"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := source.ToggleProviderBookmark(ctx, "lever", "remote-company", "remote-job"); err != nil {
		t.Fatal(err)
	}
	if err := destination.ReplaceProviderJobs(ctx, "greenhouse", "stale-company", []Job{
		{JobKey: "stale-job", Title: "Stale role", CompanyName: "Stale Co"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := destination.ToggleProviderBookmark(ctx, "greenhouse", "stale-company", "stale-job"); err != nil {
		t.Fatal(err)
	}

	if err := replaceDatabaseContents(ctx, source.conn, destination.conn); err != nil {
		t.Fatal(err)
	}

	rows, err := destination.conn.QueryContext(ctx, `SELECT provider, name FROM provider_companies`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatal("expected remote company row")
	}
	var provider, name string
	if err := rows.Scan(&provider, &name); err != nil {
		t.Fatal(err)
	}
	if provider != "lever" || name != "remote-company" {
		t.Fatalf("copied row = (%q, %q), want (lever, remote-company)", provider, name)
	}
	if rows.Next() {
		t.Fatal("local stale rows were not replaced")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	var title string
	if err := destination.conn.QueryRowContext(ctx, `
		SELECT title FROM indexed_jobs WHERE provider = 'lever' AND job_id = 'remote-job'
	`).Scan(&title); err != nil {
		t.Fatal(err)
	}
	if title != "Remote role" {
		t.Fatalf("copied job title = %q, want %q", title, "Remote role")
	}

	var bookmarkCount int
	if err := destination.conn.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM indexed_bookmarks WHERE provider = 'lever' AND job_id = 'remote-job'
	`).Scan(&bookmarkCount); err != nil {
		t.Fatal(err)
	}
	if bookmarkCount != 1 {
		t.Fatalf("copied remote bookmark count = %d, want 1", bookmarkCount)
	}
	if err := destination.conn.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM indexed_jobs WHERE provider = 'greenhouse'
	`).Scan(&bookmarkCount); err != nil {
		t.Fatal(err)
	}
	if bookmarkCount != 0 {
		t.Fatalf("stale destination job count = %d, want 0", bookmarkCount)
	}
}

func TestReplaceDatabaseContentsRollsBackWhenSourceIsIncomplete(t *testing.T) {
	ctx := context.Background()
	source, err := New(ctx, filepath.Join(t.TempDir(), "incomplete.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()

	destination, err := New(ctx, filepath.Join(t.TempDir(), "preserved.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer destination.Close()

	if err := destination.AddCompanyForProvider(ctx, "greenhouse", "keep-company"); err != nil {
		t.Fatal(err)
	}
	if _, err := source.conn.ExecContext(ctx, "DROP TABLE indexed_jobs"); err != nil {
		t.Fatal(err)
	}

	if err := replaceDatabaseContents(ctx, source.conn, destination.conn); err == nil {
		t.Fatal("replacement succeeded with an incomplete source database")
	}

	var count int
	if err := destination.conn.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM provider_companies
		WHERE provider = 'greenhouse' AND name = 'keep-company'
	`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("destination row count after failed replacement = %d, want preserved row", count)
	}
}

func TestManagedTableNamesExcludeIndexedData(t *testing.T) {
	ctx := context.Background()
	database, err := New(ctx, filepath.Join(t.TempDir(), "managed-names.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	names := database.ManagedTableNames()
	for _, excluded := range []string{"indexed_jobs", "indexed_bookmarks", "indexed_jobs_fts"} {
		for _, name := range names {
			if name == excluded {
				t.Fatalf("managed tables include excluded table %q", excluded)
			}
		}
		if _, err := database.TableColumns(ctx, excluded); err == nil {
			t.Fatalf("TableColumns(%q) succeeded for an excluded table", excluded)
		}
	}
	for _, name := range names {
		columns, err := database.TableColumns(ctx, name)
		if err != nil {
			t.Fatalf("TableColumns(%q): %v", name, err)
		}
		if len(columns) == 0 {
			t.Fatalf("TableColumns(%q) returned no columns", name)
		}
	}
	if _, err := database.TableColumns(ctx, "provider_companies; DROP TABLE indexed_jobs"); err == nil {
		t.Fatal("TableColumns accepted a request-controlled identifier")
	}
}

func TestManagedTableCRUD(t *testing.T) {
	ctx := context.Background()
	database, err := New(ctx, filepath.Join(t.TempDir(), "managed.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	if err := database.CreateTableRow(ctx, "provider_companies", map[string]string{
		"provider": "lever",
		"name":     "acme",
	}); err != nil {
		t.Fatal(err)
	}
	if err := database.CreateTableRow(ctx, "provider_companies", map[string]string{
		"provider": "lever",
		"name":     "beta",
	}); err != nil {
		t.Fatal(err)
	}
	rows, columns, total, err := database.ListTableRows(ctx, "provider_companies", "acme", 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(rows) != 1 || len(columns) != 3 {
		t.Fatalf("provider company listing total=%d rows=%+v columns=%+v", total, rows, columns)
	}
	row, _, err := database.GetTableRow(ctx, "provider_companies", map[string]string{
		"provider": "lever",
		"name":     "acme",
	})
	if err != nil || row["name"] != "acme" {
		t.Fatalf("provider company row=%+v err=%v", row, err)
	}
	if err := database.UpdateTableRow(ctx, "provider_companies",
		map[string]string{"provider": "lever", "name": "acme"},
		map[string]string{"provider": "lever", "name": "acme-renamed"},
	); err != nil {
		t.Fatal(err)
	}
	row, _, err = database.GetTableRow(ctx, "provider_companies", map[string]string{
		"provider": "lever",
		"name":     "acme-renamed",
	})
	if err != nil || row["name"] != "acme-renamed" {
		t.Fatalf("renamed provider company row=%+v err=%v", row, err)
	}
	if err := database.CreateTableRow(ctx, "job_update_runs", map[string]string{
		"run_id": "run-1", "status": "running", "target_count": "2",
	}); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateTableRow(ctx, "job_update_runs",
		map[string]string{"run_id": "run-1"},
		map[string]string{"status": "complete", "target_count": "2"},
	); err != nil {
		t.Fatal(err)
	}
	run, _, err := database.GetTableRow(ctx, "job_update_runs", map[string]string{"run_id": "run-1"})
	if err != nil || run["status"] != "complete" {
		t.Fatalf("updated job update run=%+v err=%v", run, err)
	}
	if err := database.DeleteTableRow(ctx, "job_update_runs", map[string]string{"run_id": "run-1"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := database.GetTableRow(ctx, "job_update_runs", map[string]string{"run_id": "run-1"}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleted job update run lookup error = %v, want sql.ErrNoRows", err)
	}

	if err := database.DeleteTableRow(ctx, "provider_companies", map[string]string{
		"provider": "lever",
		"name":     "acme-renamed",
	}); err != nil {
		t.Fatal(err)
	}
	if err := database.DeleteTableRow(ctx, "provider_companies", map[string]string{
		"provider": "lever",
		"name":     "acme-renamed",
	}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing delete error = %v, want sql.ErrNoRows", err)
	}
	if _, _, err := database.GetTableRow(ctx, "provider_companies", map[string]string{
		"provider": "lever",
		"name":     "acme-renamed",
	}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing row lookup error = %v, want sql.ErrNoRows", err)
	}

	if err := database.CreateTableRow(ctx, "indexed_jobs", map[string]string{"title": "blocked"}); err == nil {
		t.Fatal("managed table CRUD unexpectedly accepted indexed_jobs")
	}
	if err := database.CreateTableRow(ctx, "indexed_bookmarks", map[string]string{"title": "blocked"}); err == nil {
		t.Fatal("managed table CRUD unexpectedly accepted indexed_bookmarks")
	}
	if err := database.CreateTableRow(ctx, "indexed_jobs_fts", map[string]string{"title": "blocked"}); err == nil {
		t.Fatal("managed table CRUD unexpectedly accepted the FTS table")
	}
}

func TestManagedTableValidation(t *testing.T) {
	ctx := context.Background()
	database, err := New(ctx, filepath.Join(t.TempDir(), "managed-validation.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	if err := database.CreateTableRow(ctx, "provider_companies", map[string]string{"provider": "lever"}); !errors.Is(err, ErrInvalidTableValue) {
		t.Fatalf("missing required column error = %v, want ErrInvalidTableValue", err)
	}
	if err := database.CreateTableRow(ctx, "provider_companies", map[string]string{"provider": "lever", "name": "   "}); !errors.Is(err, ErrInvalidTableValue) {
		t.Fatalf("blank required column error = %v, want ErrInvalidTableValue", err)
	}
	if err := database.UpdateTableRow(ctx, "provider_companies",
		map[string]string{"provider": "lever", "name": "acme"},
		map[string]string{"name": ""},
	); !errors.Is(err, ErrInvalidTableValue) {
		t.Fatalf("blank primary key error = %v, want ErrInvalidTableValue", err)
	}
	if err := database.CreateTableRow(ctx, "brute_checkpoints", map[string]string{
		"provider": "lever", "min_length": "one", "max_length": "4",
		"alphabet": "abc", "next_index": "0", "total": "10",
	}); !errors.Is(err, ErrInvalidTableValue) {
		t.Fatalf("non-integer column error = %v, want ErrInvalidTableValue", err)
	}
	if err := database.CreateTableRow(ctx, "brute_checkpoints", map[string]string{
		"provider": "lever", "min_length": "1", "max_length": "4",
		"alphabet": "abc", "next_index": "0", "total": "10",
	}); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateTableRow(ctx, "brute_checkpoints",
		map[string]string{"provider": "lever", "min_length": "1", "max_length": "4", "alphabet": "abc"},
		map[string]string{"next_index": "not-a-number"},
	); !errors.Is(err, ErrInvalidTableValue) {
		t.Fatalf("invalid update error = %v, want ErrInvalidTableValue", err)
	}
	if err := database.UpdateTableRow(ctx, "brute_checkpoints",
		map[string]string{"provider": "lever", "min_length": "1", "max_length": "4", "alphabet": "abc"},
		map[string]string{"next_index": "7"},
	); err != nil {
		t.Fatal(err)
	}
	row, _, err := database.GetTableRow(ctx, "brute_checkpoints", map[string]string{
		"provider": "lever", "min_length": "1", "max_length": "4", "alphabet": "abc",
	})
	if err != nil || row["next_index"] != int64(7) {
		t.Fatalf("brute checkpoint row=%+v err=%v", row, err)
	}
	if err := database.UpdateTableRow(ctx, "brute_checkpoints",
		map[string]string{"provider": "lever", "min_length": "1", "max_length": "4", "alphabet": "abc"},
		map[string]string{"next_index": ""},
	); !errors.Is(err, ErrInvalidTableValue) {
		t.Fatalf("blank required update error = %v, want ErrInvalidTableValue", err)
	}

	if err := database.CreateTableRow(ctx, "job_update_runs", map[string]string{
		"run_id": "run-1", "status": "running", "target_count": "2", "active_slot": "",
	}); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateTableRow(ctx, "job_update_runs",
		map[string]string{"run_id": "run-1"},
		map[string]string{"active_slot": "3"},
	); err != nil {
		t.Fatal(err)
	}
	if err := database.UpdateTableRow(ctx, "job_update_runs",
		map[string]string{"run_id": "run-1"},
		map[string]string{"active_slot": ""},
	); err != nil {
		t.Fatal(err)
	}
	row, _, err = database.GetTableRow(ctx, "job_update_runs", map[string]string{"run_id": "run-1"})
	if err != nil || row["active_slot"] != nil {
		t.Fatalf("nullable active slot row=%+v err=%v", row, err)
	}
}
