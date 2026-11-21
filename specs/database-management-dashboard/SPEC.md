# Spec: Dashboard Database Management

## Objective

Extend the Go application's existing `--dashboard` so an operator can manage
application data through the browser instead of issuing SQL in a database
hosting console. The dashboard provides a safe table browser for every
operational table, including discovered provider companies, crawler
checkpoints, update runs/targets, and schema migrations. Indexed job/bookmark
data and FTS index tables are explicitly excluded.

The feature is intended for the operator running the crawler, not public
visitors. Existing job search, filtering, details, and bookmarks continue to
work.

## Tech Stack

- Go 1.27.3+, `net/http`, and `html/template`
- Existing `db` package, `database/sql`, and Turso/libSQL connection
- Existing HTMX dashboard conventions
- No new dependencies or schema changes

## User-visible behavior

- Add a clearly labeled **Manage data** area to the current dashboard, rendered
  inside the existing dashboard shell. The sidebar lists each managed table as
  a sub-section so the operator can switch tables without leaving the page.
- List only an allowlist of operational tables: provider companies, brute
  checkpoints, job update checkpoints, update runs, update targets, and schema
  migrations.
- Provide searchable, paginated table browsing and explicit add, edit, and
  delete forms.
- Allow editing every column, including primary keys, with a visible warning
  that changing a primary key does not update references in other tables.
- Require database-not-null values during creates and edits. Optional blank
  values are stored as `NULL`; integer columns reject non-numeric input.
- Allow deleting a row only after an explicit confirmation.
- Do not provide arbitrary SQL execution, arbitrary table/column editing,
  schema migrations, or access to indexed job/bookmark/FTS tables.
- Use the already configured local or remote database; do not introduce a
  second connection or provider fetches.
- Keep existing dashboard views and CLI behavior intact.

## Commands

- Format: `gofmt -w dashboard.go jobs_test.go db/db.go db/db_test.go`
- Test application: `go test .`
- Test database module: `go test .` from `db/`
- Run locally: `go run . --dashboard`
- Build: `go build .`

## Project Structure

- `dashboard.go` — data-management page, table forms, and HTTP handlers,
  following existing dashboard organization.
- `db/db.go` — allowlisted, parameterized methods for listing table columns and
  rows plus inserting, updating, and deleting rows.
- Existing Go test files — database CRUD/validation and dashboard handler
  coverage.
- `README.md` — explain the dashboard's data-management capability and its
  access limitations.

## Code Style

Use parameterized SQL with quoted identifiers only from the server-side
allowlist, never from request input. Keep HTTP errors explicit and render
errors as unsuccessful operations:

```go
if err := database.UpdateTableRow(r.Context(), table, identity, values); err != nil {
	status, message := dashboardTableWriteError(err)
	http.Error(w, message, status)
	return
}
```

Follow existing Go naming, formatting, context propagation, `net/http`
handlers, and template escaping. Do not silently coerce invalid input.

## Testing Strategy

- Unit tests for allowlist enforcement, insert, update, delete, identity
  constraints, integer validation, and required-field validation.
- HTTP handler tests for method restrictions, invalid input, missing records,
  persistence, confirmation flow, same-origin checks, and visible error
  responses.
- Verify existing dashboard and job/bookmark tests remain green.
- Run `gofmt`, `go test .`, and database-module `go test .`; no live Turso
  account or provider access is required.

## Boundaries

- **Always:** Use context-aware parameterized queries; validate before writing;
  confirm destructive actions; preserve current search/dashboard behavior;
  reject data-management requests whose Host is not a loopback host or whose
  Origin does not match that host.
- **Ask first:** Make the dashboard manage tables beyond the operational
  allowlist or indexed data; change schema; add dependencies; or expose write
  operations on a non-loopback interface without an authentication decision.
- **Never:** Add a general-purpose SQL console, permit request-controlled SQL
  identifiers, expose `indexed_jobs`, `indexed_bookmarks`, or FTS tables, or
  silently report failed writes as successful.

## Success Criteria

1. An operator can select and view/search/page through every operational
   database table in the allowlist.
2. The operator can add, edit, and delete rows through validated forms without
   using SQL.
3. Writes persist to the configured local or remote database and refresh the
   table view.
4. Destructive and invalid operations provide explicit confirmation or errors.
5. `indexed_jobs`, `indexed_bookmarks`, and FTS/index tables are not exposed.
6. Existing dashboard behavior and tests continue to work.

## Decisions

- The table allowlist is fixed in code: `provider_companies`,
  `brute_checkpoints`, `job_update_checkpoints`, `job_update_runs`,
  `job_update_targets`, and `schema_migrations`. Indexed job/bookmark and FTS
  tables are excluded.
- Register data-management routes only when the dashboard binds to a loopback
  address (`localhost`, `127.0.0.1`, or `::1`). A custom non-loopback bind
  retains existing dashboard functionality but has no data-management routes.
  Data-management requests also require a loopback Host and, when supplied, a
  matching same-origin Origin.
- Primary-key columns are editable, but changing one does not cascade to other
  tables that reference it by convention. The edit form displays this warning.
- Data management renders inside the shared dashboard shell as the `/?table=`
  view, with one sidebar sub-section per managed table. `/data`,
  `/data/edit`, and `/data/delete/confirm` remain the form and write routes;
  successful writes redirect back to `/?table=...`.
- Optional blank values become `NULL`; not-null columns keep an empty string
  only when they declare a default. Integer columns require whole numbers, and
  primary keys cannot be blank.
- Deleting a row is immediate after confirmation; no soft-delete is applied to
  operational tables.

## Open Questions

- None for this release.
