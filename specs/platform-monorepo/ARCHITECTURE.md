# Platform monorepo architecture

## System boundary

The platform has one global jobs catalog. Public users search it without an account and save jobs locally. A single managing team operates discovery, updates, releases, devices, and recovery through the admin application.

```mermaid
flowchart LR
  User[Public user] --> Web[Vercel public web]
  Web --> PublicAPI[Public control-plane API]
  Admin[Auth0 admin] --> AdminWeb[Vercel admin app]
  AdminWeb --> Gateway[Admin server gateway]
  Gateway --> AdminGRPC[Admin control-plane gRPC]
  Windows[Windows Tauri client and runner] -->|anonymous public search| PublicAPI
  Windows --> MTLS[mTLS gateway]
  MTLS --> RunnerGRPC[Runner control-plane gRPC]
  RunnerGRPC --> Scheduler
  Scheduler --> Crawler[Trusted crawler core]
  Crawler --> Jobs[(Turso jobs data)]
  AdminGRPC --> Control[(Turso control data)]
  RunnerGRPC --> Control
  Scheduler --> Redis[Upstash Redis]
  Control --> Backup[Encrypted Cloudflare R2 backups]
```

The platform has one Go codebase and three Cloud Run deployment entrypoints. It is not a microservice split. The public HTTPS gateway routes public JSON requests and the exact bootstrap `Enroll` RPC to the public entrypoint. The admin gRPC entrypoint is reachable through its public HTTPS route but usable only with a valid Auth0 token, active admin record, and applicable grant; all browser flows go through the Vercel admin server gateway. The runner gRPC entrypoint is reachable only through the mTLS gateway. Each entrypoint runs the same versioned modules and uses the same control and jobs stores.

The public app calls a same-origin Next.js gateway. The admin browser calls a server-side gateway. Both gateways prevent browsers from receiving runner-control data. The Windows runner makes outbound gRPC lease-polling requests through the mTLS gateway. `RESEARCH.md` records the deployment constraints behind these boundaries.

## Roles and authorization

Auth0 is the administrative identity provider. It requires MFA for every administrator login. An Auth0 Action writes approved group identifiers to the namespaced access-token claim `https://platform.example/admin_groups`. Do not use the reserved `groups` claim. The deployment configuration provides the immutable `super_admin_group_id` value. The admin gateway maps that exact value to super-admin.

The control plane admits an administrator only when a valid Auth0 subject maps to an active `Admin` row. A super-admin claim grants every permission. An active administrator without that claim receives only the explicit global grants in `PermissionGrant`. The gateway rejects a valid Auth0 principal with no active `Admin` row. It does not reject ordinary active administrators before applying their grants.

Every other administrator starts with no permissions. The initial permission registry is:

```text
admins.manage       devices.read          devices.quarantine
runners.dispatch    campaigns.manage      releases.approve
data.recover        audit.read             telemetry.read
```

Every administrative mutation writes an append-only audit event. Events form a hash chain with periodic checkpoints signed by a managed key service. The deployment proof selects the signing-key service and records its custody and rotation procedure.

First-admin bootstrap: deployment configuration supplies the initial Auth0 OIDC subject and a one-time bootstrap token to a control-plane CLI, never to a browser or public RPC. The CLI atomically creates the first active `Admin` row and its initial `admins.manage` grant, writes an audit event, and disables itself permanently after the first admin exists. Subsequent administrator creation goes through `AdminService.CreateAdmin`, which requires `admins.manage`. The bootstrap subject and token are proof-gated deployment values, not repository defaults.

## Runner model

The Windows client is a Tauri 2 shell that reuses the static React/shadcn public UI and starts a separate per-user Rust background runner at operating-system sign-in. The WebView and runner communicate through allowlisted lifecycle IPC; closing the search window does not disable scheduled work. There is no end-user product account. Settings exposes a disable control through `RunnerBridge`. Disabling immediately prevents new work, cancels the active workload, reports partial progress, and retains the device record. Android may use Tauri Mobile for the same static public UI after its proof gate, but never runs workloads.

Enrollment creates a stable generated device ID and an installation key pair. Managed-pilot installation receives a single-use provisioning token through team-controlled installation tooling. The installer calls only `/platform.runner.v1.EnrollmentService/Enroll` through the public HTTPS gateway on the public Cloud Run entrypoint. That entrypoint exposes public JSON plus this one enrollment handler; it does not expose `RotateCertificate` or any other runner RPC. Enrollment uses transport TLS but no client certificate because none exists yet. The handler checks `enrollment_requests`, then atomically consumes the token, creates the pending device, and stores the enrollment response in the same transaction. A retry with the same token, request ID, and body returns that stored response. The token never persists in client settings or runner storage. The mTLS runner gateway rejects requests without a valid device certificate.

The runner uses mTLS after bootstrap. The control plane records a pending device after automated integrity checks and rate limits pass. Certificates rotate automatically. Each lease carries a separate short-lived credential. Certificate rotation does not revoke a compromised certificate by itself. The mTLS proof must implement a control-plane deny list keyed by verified certificate serial number or fingerprint.

Runners are untrusted. They receive only an attested workload digest, a short-lived registry pull credential, declared egress rules, a signed policy, and an assigned lease. They do not receive a database credential, persistent registry credential, or privileged service secret.

The first Windows rollout is a managed-device pilot. The OCI runtime must prove installation, isolation, update, cleanup, and rollback before broader use. Android does not run workloads in the first release.

## Scheduling and ingestion

The control plane schedules due refreshes before brute-force campaigns. A refresh lease contains one provider and one company. A brute-force campaign contains a provider, finite candidate range, global request budget, and stop policy. `campaigns.manage` controls campaign lifecycle.

Range leases are exclusive and expire. The scheduler assigns a chunk sized for a short target execution window. A time-expired runner reports completed intervals and a result digest. The scheduler records those intervals and reissues only incomplete work. Duplicate reports are safe.

Each runner submits bounded raw provider responses with a typed provider signal and HTTP status. The control plane validates the lease, device ownership, payload size, provider state, policy, permit, and result digest, then writes the result receipt and outbox event in one control-data transaction. The crawler-core ingestion worker claims the event and writes normalized catalog records plus a jobs-plane ingest receipt in one jobs-data transaction. Only after that commit does it consume the outbox event and mark the control receipt jobs-committed. Accepted raw payloads are discarded after parsing. Failed samples remain available to permitted administrators for seven days.

Every provider has one global request budget. A runner acquires a `RequestPermit` from the control plane before every provider request. The scheduler records every issued permit durably, then caches the current window in Redis. A control-plane restart rebuilds the cache from durable permits. A permit that expires without a result remains consumed. This can underuse a provider budget after a runner failure, but cannot increase it.

A route-level `429` may cool that route and rotate work within the global budget. Repeated rate limits create a provider cooldown that resumes automatically after its deadline. Access-control or challenge signals stop the provider until an authorized admin resumes it. The service verifies samples of positive and negative results and quarantines devices that repeatedly submit invalid or policy-violating reports.

Proxy source configuration is central. Sources provide unauthenticated public endpoint lists. The runner fetches and filters those lists locally. It does not receive proxy credentials or a proxy endpoint from the control plane. `LocalRouteState` is runner-local state with `route_hash`, `state`, `consecutive_failures`, `cooldown_until`, and `last_used_at`. Proxy pools and health results are local and short-lived.

When proxy transport fails and a pool exhausts, a lease may fall back to direct egress under the same budget. It never falls back after a provider cooldown or access-control stop. Credentialed proxy sources or centrally distributed proxies require a separate approved interface and are not part of this architecture.

## Data and recovery

The first release has two Turso data planes:

- **Control data.** Administrators, permissions, devices, runners, policies, campaigns, leases, releases, audit events, and provider state.
- **Jobs data.** Companies, normalized jobs, availability state, source provenance, and search indexes.

Both data planes use ordered migrations with a migration ledger. Cutover imports existing normalized companies and jobs only. A removed job becomes unavailable after provider evidence or repeated successful refresh misses. It is not immediately deleted.

Encrypted backups are stored independently in Cloudflare R2. The backup job encrypts archives before upload because R2 provider-managed encryption does not provide customer-controlled key custody. The initial recovery objective permits up to 24 hours of data loss and four hours to restore service. The team runs and audits a non-production restore drill each quarter. Multi-account Turso failover is deferred until replication and promotion semantics are specified.

## Delivery and observability

Protected GitHub Actions workflows build, attest, and sign Windows releases and GHCR workload images. The control plane accepts a workload only when its digest and attestation match the signed catalog. Eligible devices update automatically after active work drains. A failed canary halts rollout, rolls canaries back, writes an audit event, and needs permitted-admin approval before retry.

The runner supports the current and previous two protocol versions. Devices below the supported floor are quarantined after a grace period.

PostHog receives pseudonymous operational telemetry. It can include OS and app version, runner health, resource use, network class, and coarse region. It excludes raw IP addresses, browser identifiers, file paths, job payloads, and credentials. Disable web autocapture and session replay unless a separate approved allowlist requires them. Disable GeoIP enrichment when it can retain more location precision than coarse region.

## Deployment decision and proof gates

Vercel hosts `apps/web` and `apps/admin` as separate projects with separate domains, environment variables, and deployment protection. Upstash Redis coordinates short-lived scheduling and rate-budget state. Cloud Run hosts the Go control plane. A separate mTLS-capable gateway is required because direct Cloud Run authentication does not satisfy the device mTLS requirement.

The leading gateway candidate is a Google Cloud external Application Load Balancer with mTLS, a serverless network endpoint group, and Cloud Run ingress restricted to `internal-and-cloud-load-balancing`. The gateway forwards only its verified certificate identity headers. The control plane trusts those headers only when direct Cloud Run ingress is blocked. The proof gate must validate this path and measure its cost before production.

The architecture remains incomplete until both proof gates pass:

1. The public HTTPS gateway proves public JSON and certless `Enroll` routing while denying every other runner RPC; Vercel public and admin gateways prove their deployed request paths and Auth0 denial behavior. The mTLS gateway then proves certificate issuance, rotation, revocation and deny-list propagation, certificate identity forwarding, gRPC leasing, direct-ingress denial, and monthly cost.
2. The managed Windows pilot proves the OCI runtime and user-device lifecycle.
