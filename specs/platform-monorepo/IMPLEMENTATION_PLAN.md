# Platform monorepo implementation plan

## Goal

Build one repository for a public job catalog, a privileged operations platform, managed Windows runners, and future Android search clients.

The plan follows `CAPABILITY_MAP.md` and `ARCHITECTURE.md`. No production runner rollout occurs before both proof gates pass.

## Landing order

1. **Repository foundation.** Move the root Go crawler, `db`, and nested `frontend/` project into the target layout. Replace nested Git ownership with one repository. Add npm and Go workspaces and root checks.
2. **Contracts and data planes.** Add runner/admin Protobuf, the public OpenAPI document, generated clients, versioned migrations, separate control and jobs stores, catalog-only import, per-plane encrypted R2 exports, and a restore drill. Compile both Protobuf sources and validate OpenAPI in CI.
3. **Control plane.** Build the modular Go service. Public JSON and the exact certless `Enroll` handler use the public entrypoint; every other runner RPC uses mTLS. Add Auth0 administration, global permission grants, tamper-evident audit events, and Upstash-backed coordination.
4. **Scheduler and crawler core.** Extract trusted parsers. Add provider budgets, campaign and range leases, refresh leases, partial interval reports, sampled verification, and idempotent ingest.
5. **Web applications and shared client UI.** Move the existing web app to `apps/web`. Extract shadcn/Coolicons/Motion primitives into `packages/ui` and public client screens into `packages/public-ui`, with typed platform adapters and no Next.js server imports. Add the same-origin public API gateway and `apps/admin` with Auth0 and a server-side gRPC gateway. Deploy public, admin, and runner Cloud Run entrypoints from the same Go image.
6. **Release system.** Build protected GitHub Actions workflows that attest and sign releases and OCI images in GHCR. Add canary rings, automatic rollback, and three-version runner compatibility.
7. **Cloud gateway proof.** Deploy a non-production runner Cloud Run entrypoint behind an mTLS-capable gateway. Verify bootstrap enrollment, certificate rotation, revocation deny-list propagation, verified-header stripping, gRPC lease polling, load-balancer reconnect, and monthly cost.
8. **Windows runner proof.** Run a managed-device Tauri pilot. Verify the static shared React bundle, native public API and local-save adapters, per-user installation, single-use provisioning token, enrollment, local policy, OCI runtime lifecycle, runner IPC, cancellation, cleanup, update, rollback, and quarantine.
9. **Controlled rollout.** Enable the Windows runner only after both proof gates pass. Expand canaries by policy. Keep Android as public search and local saves only.

## Invariants

- A public client never receives a Turso credential.
- Every runner report is untrusted until the control plane validates it and the crawler core parses it.
- A runner has one stable enrollment identifier, a rotating device certificate, and a job-scoped lease credential.
- Jobs and companies are imported once from the existing catalog. Local bookmarks, proxy files, checkpoints, and dashboard state do not migrate.
- Provider budgets are global. A route may rotate after ordinary transport failures and route-level rate limits, but explicit access-control or challenge signals stop the provider until an authorized admin resumes it.
- Direct egress is permitted only after proxy exhaustion from transport or proxy failure. It shares the global provider budget and never follows a cooldown or access-control stop.
- A campaign uses expiring range leases. A partial lease reports complete intervals, and the scheduler reissues only the remainder.
- A lease changes from offered to active only through a matching device and offer-token acknowledgement.
- The control plane records one durable provider permit before every provider request. Redis can cache permit capacity but cannot authorize a request alone.
- The runner entrypoint trusts mTLS identity headers only after the gateway strips client values and Cloud Run blocks direct internet ingress.
- Admin mutations are audited for seven years. Runner logs and telemetry expire after 90 days unless preserved for an investigation.

## Required evidence per PR

Each PR needs a unit check, a live check, and a performance or capacity check. The foundation PR also proves that no nested Git repository remains. The proof-gate PRs require recorded observed evidence, not only test output.

