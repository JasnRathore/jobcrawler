# Platform monorepo capability map

## Goal

Build one repository for a public job catalog, a privileged operations platform, managed Windows runners, and future Android search clients. `arch.png` is the starting picture. `ARCHITECTURE.md` is the accepted design.

## Accepted boundaries

- The catalog is global and public. End users do not have accounts, tenants, or cloud-synced saves.
- Public users search jobs and save jobs locally per installation.
- Only one managing team operates the platform. Super-admins have every permission. Admins start with no permissions and receive global named grants.
- The Windows client is the first runner host. It runs per user at operating-system sign-in, has no product sign-in, and provides one Settings control to disable the runner.
- Android ships as search and local-save only until an equivalent workload sandbox exists.
- The control plane owns all authoritative state. Runners receive short-lived lease and registry credentials. They never receive Turso credentials.

## Target repository shape

```text
apps/
  web/                    Public Next.js job-search app on Vercel
  admin/                  Privileged Next.js admin app on Vercel
  windows/                Tauri 2 Windows shell and per-user Rust background runner
  android/                Future Tauri Mobile or fallback-native Android search client
services/
  control-plane/          Go public API, gRPC API, scheduler, audit, and placement modules
packages/
  proto/                  Protobuf source and generated Go and TypeScript bindings
  crawler-core/           Provider parsing, discovery, and job-indexing logic
  data/                   Versioned control and jobs data migrations and access code
  public-contracts/       OpenAPI schema and public-client bindings for every platform
  public-ui/              Shared public search screens, job components, hooks, and client state
  platform-adapters/      Typed gateway, local-save, lifecycle, and runner bridges per shell
  design-tokens/          shadcn/Tailwind variables and platform-neutral semantic tokens
  ui/                     Shared shadcn React primitives, Coolicons, and Motion components
infra/
  github/                 Protected build, attestation, and release workflows
  gcp/                    Cloud Run and mTLS-gateway deployment definitions
  vercel/                 Public and admin deployment definitions
  backup/                 Encrypted Cloudflare R2 backup and restore tooling
docs/
  architecture/           Runbooks and approved records
```

The root uses npm workspaces, a Go workspace, and GitHub Actions. It does not add a build orchestrator until measured build needs justify one.

## UI sharing

Tauri is the default desktop shell because it lets the platform reuse the React/shadcn UI instead of recreating it for Windows. Tauri Mobile is a proof-gated option for Android with the same reuse goal. The shared code is the client UI, not the Next.js server application.

| Layer | Sharing rule |
|---|---|
| `packages/ui/` | One React component library for web, admin, and Tauri shells: shadcn primitives, Coolicons, Motion components, layout, dialogs, tables, and accessible states. Admin-only privileged composites stay in `apps/admin`. |
| `packages/public-ui/` | Shared public search, filters, job cards, job detail, pagination, empty/error states, and local-save views used by web, Windows, and Android. Components are React client components and cannot import Next.js server-only APIs. |
| `packages/design-tokens/` | shadcn/Tailwind variables and semantic tokens consumed by all shared components. Motion respects the platform reduced-motion setting. |
| `packages/public-contracts/` | Public OpenAPI schema, generated client types, validation fixtures, cursor behavior fixtures, and example responses. |
| `packages/platform-adapters/` | Typed `JobsGateway`, `SaveStore`, `Lifecycle`, and `RunnerBridge` interfaces. Next.js, Tauri Windows, and Android each provide an implementation; shared UI never calls platform APIs directly. |
| `apps/web` | Next.js/Vercel shell. It uses shared public UI and its same-origin `JobsGateway`; admin shares `packages/ui` primitives but not public product pages. |
| `apps/windows` | Tauri 2 shell serving the static shared React bundle in its WebView, plus the per-user Rust background runner and native runner Settings. The Tauri `JobsGateway` uses a native allowlisted HTTPS command to the public API; `SaveStore` uses local Tauri storage. |
| `apps/android` | Tauri Mobile candidate using the same static public UI and local-save adapter. If its proof gate fails, only the thin Android shell is replaced with a native toolkit; `packages/public-ui` remains the browser-based reference implementation, not code copied into a second component library. |

Tauri acts as a static web host, so the Windows/Android bundles use SSG or SPA output. Shared components cannot depend on Next.js SSR, route handlers, server actions, cookies, or Vercel APIs. The Next.js server gateway is one `JobsGateway` implementation; Tauri shells use their native implementation against the same anonymous public API. No shell receives Turso credentials, privileged admin contracts, or runner-control data in its public UI bundle.

### Component injection contract

Shared components receive their functional dependencies as typed props at the shell composition boundary. They contain rendering, local interaction state, accessibility behavior, and Motion transitions only. They do not import a gateway singleton, Next.js APIs, `@tauri-apps/api`, or platform storage directly.

```tsx
export type JobSearchProps = {
  searchJobs: (input: SearchJobsInput) => Promise<JobSearchPage>;
  getJob: (key: JobKey) => Promise<Job>;
  saveJob: (key: JobKey) => Promise<void>;
  removeSavedJob: (key: JobKey) => Promise<void>;
};

export function JobSearch(props: JobSearchProps) {
  // Shared rendering and interaction only.
}
```

The Next.js wrapper supplies functions that call its same-origin route handlers. The Tauri wrapper supplies TypeScript functions that call `invoke()`; those Rust commands enforce the public API origin allowlist, perform HTTPS or local storage operations, and return the same generated contract types. Android uses the corresponding Tauri Mobile adapter if its proof gate passes. Wrappers normalize transport errors into one UI-facing error type and preserve the public request and cursor rules. Each wrapper is tested against the same contract fixtures, so changing shells does not change component behavior.

`packages/proto` remains limited to privileged admin and runner bindings. Local saves remain per installation behind `SaveStore` and never synchronize. The Windows Tauri shell and background runner are separate processes with explicit lifecycle IPC; closing the search window does not silently disable scheduled work, and the Settings disable action uses the same runner cancellation path as before.

The Android proof gate covers WebView compatibility, accessibility, reduced motion, packaging, offline behavior, and local saves. It does not authorize Android workloads. Tauri's official frontend and sidecar constraints are recorded in `RESEARCH.md`.

## Core records

```text
Admin                id, oidcSubject, state
PermissionGrant      adminId, permission
Device               id, platform, publicKeyDigest, state, trust, protocolVersion, runnerVersion, policyVersion, lastSeenAt
RunnerPolicy         version, resourceCaps, enrollmentGates, protocolFloor, signature
WorkloadDefinition   id, imageDigest, attestation, egressAllowlist
Campaign             id, name, kind, provider, range, state, requestBudget, stopPolicy
RangeLease           campaignId, intervals, deviceId, expiresAt, state
RefreshLease         provider, company, deviceId, expiresAt, state
ProviderState        provider, state, cooldownUntil, stopReason
ProviderPermit       id, provider, epochStart, leaseId, issuedAt, expiresAt, state
ResultReceipt        leaseId, permitId, resultDigest, state, providerSignal, parserOutcome
JobIngestReceipt     leaseId, permitId, resultDigest, parserOutcome, committedAt
DataPlane            role, endpointReference, state
Release              version, ring, state, protocolRange, migrationRanges, attestation
AuditEvent           sequence, previousHash, payloadHash
AuditCheckpoint      sequence, hash, signature, signatureKeyVersion
```

`DataPlane` has one writable control database and one writable jobs database in the first release. Turso-account failover is deferred. Encrypted backups go to Cloudflare R2, and recovery uses a quarterly audited restore drill.

## Modules and order

| Module id | Responsibility | Depends on |
|---|---|---|
| `monorepo-foundation` | Repository moves, npm and Go workspaces, CI, and root commands. | none |
| `contracts` | Public OpenAPI schema, Protobuf definitions, generated bindings, and fixtures. | `monorepo-foundation` |
| `data-planes` | Versioned migrations, control and jobs stores, R2 backup, and restore tooling. | `monorepo-foundation` |
| `control-plane` | Go service modules for public API, gRPC, auth, audit, and placement. | `contracts`, `data-planes` |
| `scheduler` | Provider budgets, campaigns, expiring leases, progress intervals, and refresh work. | `control-plane` |
| `crawler-core` | Trusted parsing, result validation, and catalog writes. | `contracts`, `data-planes` |
| `client-ui` | Shared shadcn/Coolicons/Motion components, public screens, design tokens, function-prop contracts, and shell adapters. | `contracts`, `monorepo-foundation` |
| `windows-runner` | Tauri static UI shell, Rust enrollment, mTLS, policy enforcement, untrusted lease execution, updates, Settings, and runner IPC. | `scheduler`, `contracts`, `client-ui` |
| `web-public` | Next.js anonymous search and local saves through a same-origin gateway, composed from shared components. | `control-plane`, `client-ui` |
| `web-admin` | Auth0-authenticated admin portal and gRPC gateway using shared UI primitives only. | `contracts`, `control-plane`, `client-ui` |
| `release-system` | GHCR workload catalog, signed artifacts, canaries, rollback, and protocol floor. | `windows-runner` |
| `observability` | Bounded device telemetry, audit checkpoints, and operational dashboards. | `control-plane`, `windows-runner` |
| `android-search` | Tauri Mobile or fallback-native public search and local saves using the public contracts and adapters. | `client-ui`, `contracts` |

Build order: foundation → contracts and data planes → control plane → scheduler and crawler core → shared client UI and Next.js web/admin → Tauri Windows runner → release system → Cloud Run gateway proof → managed Windows pilot → observability → Android shell proof.

## Proof gates

1. A prototype must prove the Cloud Run mTLS gateway, including cost and certificate lifecycle, before production deployment.
2. A managed-device Windows pilot must prove OCI runtime installation, workload isolation, update, cleanup, and rollback before user-device rollout.

