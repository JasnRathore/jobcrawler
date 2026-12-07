# Monorepo migration

## Scope

The migration creates one repository without changing public crawler behavior until its replacement is verified. It imports the current normalized company and job catalog into the new jobs data plane. It does not import local bookmarks, proxy lists, brute-force checkpoints, dashboard state, or nested Git history that cannot be preserved by Git-aware moves.

## Target moves

| Current path | Target path | Owner after move |
|---|---|---|
| Root Go crawler | `packages/crawler-core/` and `apps/windows/` | Crawler core and Windows runner |
| `db/` | `packages/data/` | Data package |
| `frontend/` | `apps/web/` | Public web application |
| Local dashboard | Temporary compatibility command, then retired | Migration only |
| Root specifications | `specs/` | Repository documentation |

`apps/admin/`, `apps/windows/`, `packages/proto/`, `packages/public-contracts/`, `packages/ui/`, `packages/public-ui/`, `packages/platform-adapters/`, `packages/design-tokens/`, and `services/control-plane/` are new paths. They do not inherit code until the owning contract exists. `apps/windows/` contains the Tauri 2 shell and its per-user Rust background runner.

## Foundation sequence

1. Record the current root and nested repository commits.
2. Add the root npm workspace and Go workspace without moving implementation code.
3. Add root commands that run the existing Go and Next.js checks from their current paths.
4. Verify a clean checkout installs dependencies and runs both existing suites.
5. Use Git-aware moves for code owned by the root repository.
6. Import the nested frontend content after removing its nested Git metadata in the migration branch. Record the old frontend commit in the migration note.
7. Update imports, module paths, CI paths, documentation, and deployment roots.
8. Verify root commands from a clean checkout. Delete compatibility commands only after their callers move.

## Shared UI extraction

The frontend migration preserves the existing Next.js behavior before adding Tauri. It does not fork components into desktop or mobile copies.

1. Inventory the existing shadcn, Coolicons, Motion, and application components and record their direct Next.js, browser, storage, and network dependencies.
2. Move dependency-free shadcn primitives and shared visual tokens into `packages/ui` and `packages/design-tokens`. Preserve accessibility behavior and reduced-motion handling.
3. Move public search, filter, job card, job detail, pagination, and local-save components into `packages/public-ui`. Replace direct API and storage calls with typed function props; shared components cannot import Next.js or Tauri APIs.
4. Implement the Next.js `JobsGateway` and `SaveStore` wrappers first. Compose the existing pages with those functions and verify the old and new UI against the same contract fixtures, keyboard flows, and visual snapshots.
5. Add the Tauri static shell only after the Next.js composition passes. Implement TypeScript wrappers around allowlisted Rust IPC commands for public HTTPS and local saves, then inject those functions into the same components.
6. Run the shared component suite with mocked props and each shell adapter against the same fixtures. A failure belongs to the shell adapter unless it also fails with mocks; no shell-specific component fork is created as a workaround.

The Next.js application remains the reference implementation during extraction. Tauri is cut over only after its static bundle, native API adapter, local saves, offline behavior, accessibility, and runner lifecycle IPC pass the Windows pilot checks.

## Catalog import

The catalog importer is a rerunnable command. It reads the old normalized company and job records, validates each row at the importer boundary, writes deterministic source provenance, and records an import batch.

The batch key is the source database fingerprint and importer version. Re-running a completed batch returns its stored summary. A partially completed batch resumes from durable per-record outcomes. The importer never writes raw proxy state, local user saves, or checkpoint ownership into control data.

The importer validates these properties before it marks a batch complete:

- Each imported company has a supported provider and canonical slug.
- Each imported job links to an imported company and has a canonical external listing URL.
- Duplicate provider and external-job identifiers collapse to one normalized job record.
- The destination count, failed-row count, and source fingerprint appear in the import audit event.

## Cutover criteria

Before evaluating the criteria below, the source catalog is snapshotted and source writes are frozen. The public web app may use the new public API only after these conditions hold:


1. A fixture database produces the same search result ordering through the old query path and new API.
2. The catalog importer passes a repeat-run test without duplicate rows.
3. The new jobs data plane restores from an R2 backup in a non-production drill.
4. The public API rejects invalid filters and protects Turso credentials from browser output.
5. The admin gateway denies a user without a required permission.
6. Source snapshot and change freeze: before cutover, the source catalog is snapshotted and writes are frozen. A final delta reconciliation compares source row counts, fingerprint, and latest `last_verified_at` against the imported jobs plane. Cutover proceeds only when the delta is zero or within the approved tolerance.

The existing local command remains available only until the new crawler core and control-plane path verify equivalent authorized discovery and refresh behavior. The removal PR updates every caller and deletes the compatibility path in the same change.

The Windows migration cannot promise container support for every Windows device. Microsoft documents container-host requirements that exclude Windows Home and add virtualization requirements for Hyper-V isolation. The managed-device pilot selects the OCI runtime, OS-image family, isolation mode, privilege model, and supported Windows editions before broader rollout.

## Migration ledger verification and rollback

Every migration records its version, name, SHA-256 checksum, and applied-by release version in `schema_migrations` (DATA_MODEL.md). Before a release is considered deployed:

1. The migrator checks that each recorded version and checksum matches the source migration file. A mismatch halts deployment.
2. A failed migration transaction records no migration row. Partial migrations are never left applied.
3. Rollback is forward-only: a bad migration is corrected by a new migration that reverses its effect. No migration file is ever edited after release.
4. The control and jobs planes migrate independently. A release manifest declares the minimum and maximum supported schema version for each plane. Deployment stops when the target data plane is outside that range.
5. After cutover, each plane's applied schema version is verified against that plane's own minimum and maximum in the release manifest before the scheduler resumes issuing leases. The planes need not have equal version numbers. A plane outside its declared range blocks cutover (see "Backup cutover" in OPERATIONS.md).
