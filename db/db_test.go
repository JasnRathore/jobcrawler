package db

import (
	"context"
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
