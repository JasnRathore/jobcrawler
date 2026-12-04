# Spec: Job Dashboard

- **Status:** Implemented; local verification complete
- **Scope:** Rename and redesign the Go app's local `--browse` experience
- **Reference:** User-provided Linear dashboard screenshot; use its visual language
  and pane arrangement without copying product-specific content or branding

## Objective

Turn the existing local job browser into a dark, Linear-inspired dashboard for
searching indexed roles and managing saved jobs. The dashboard should feel like
a compact multi-pane workspace while preserving the crawler's existing search,
filter, bookmark, and pagination behavior.

This applies to the Go app's local browser, not the separate `frontend/` Next.js
project.

## User-visible behavior

- The visible feature name is **Dashboard** and the command is `dashboard`.
  The earlier `--dashboard` flag and its `--browse` alias were removed by the
  CLI consistency change.
- Preserve the current default listen address and `--addr` behavior.
- Arrange the desktop view as four adjacent panes inspired by the reference:
  navigation, matching jobs, selected-job content, and job properties.
- Navigation exposes All jobs and Saved jobs, including the saved count.
- Keep the existing search and filters available in the results pane.
- Selecting a result shows its description and actions in the content pane;
  its metadata appears in the properties pane. Select the first result when
  results load and show a useful empty state when none match.
- Preserve saved-job toggling, pagination, external job links, and filter state.
- On narrow viewports, panes may stack or collapse but every existing action
  must remain usable.
- The visual treatment uses near-black canvas/surfaces, subtle borders,
  restrained blue accents, high-contrast text, and compact typography. Keep
  the current job-search information architecture and avoid adding unrelated
  dashboard features.

## Tech Stack and Boundaries

- Go `net/http` and `html/template`, existing SQLite/Turso database interface,
  and existing HTMX integration.
- No new dependencies, database changes, or separate frontend implementation.
- Keep dashboard rendering and its handlers in `dashboard.go`; leave shared job
  parsing/update helpers in `jobs.go`.
- Keep existing HTTP paths unless a change is needed for selection; preserve
  current query parameters and bookmark semantics.

## Commands

- Format: `gofmt -w dashboard.go jobs.go main.go`
- Test: `go test ./...`
- Run locally: `go run . --dashboard`
- Compatibility: `go run . --browse`

## Project Structure

- `dashboard.go` — dashboard models, HTML/CSS templates, and HTTP handlers.
- `main.go` — preferred dashboard flag, compatibility alias, validation, and
  mode startup.
- `README.md` — CLI usage and dashboard description.
- `jobs_test.go` and CLI tests — rendering, routes, selection, and flag behavior.

## Code Style

Keep the existing standard-library Go patterns and template-driven rendering.
Avoid introducing a client-side framework or duplicating job persistence logic.
For example:

```go
if err := dashboardPageTemplate.Execute(w, page); err != nil {
	log.Printf("render dashboard: %v", err)
}
```

## Testing Strategy

- Add focused CLI tests proving `--dashboard` starts dashboard mode and
  `--browse` remains a working compatibility alias.
- Add handler/template tests for the four-pane shell, selected job, empty state,
  filtering, and bookmark behavior as appropriate to the existing test seams.
- Run `gofmt` and `go test ./...`.
- Do not require live providers or external services for tests.

## Boundaries

- **Always:** Preserve saved-job state, existing filters, pagination, graceful
  shutdown, and the local-only nature of dashboard mode.
- **Ask first:** Adding packages, changing database schema, renaming the
  `dashboard` command, or changing the default listen address.
- **Never:** Modify the separate Next.js project, send job requests from the
  dashboard, or copy Linear branding/content into the app.

## Success Criteria

1. `--dashboard` launches the same local job experience and presents the
   four-pane layout at desktop widths.
2. `dashboard` serves the local job experience.
3. Search, filters, saved count/toggle, pagination, job details, and external
   links behave as before.
4. The layout remains usable on narrow screens, and the styling matches the
   dark, restrained dashboard direction of the supplied reference.
5. `go test ./...` passes.

## Open Questions

- None. The legacy `--browse` alias was removed with the root flags.
