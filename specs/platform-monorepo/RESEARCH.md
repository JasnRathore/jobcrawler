# Platform monorepo research findings

This document adds implementation facts to the accepted architecture. It does not change an accepted deployment, identity, storage, or runner decision. The cited material is first-party documentation only.

## Web deployment boundary

Vercel supports multiple projects from one monorepo. Its documented model creates one Vercel project for each deployed directory and assigns each project its own root directory. Configure `apps/web` and `apps/admin` as separate Vercel projects. That preserves the accepted public and privileged deployment boundary. A commit can still deploy both projects. Vercel can skip an unchanged workspace project when the repository uses supported workspaces and declares internal dependencies.

Source: [Vercel monorepos](https://vercel.com/docs/monorepos).

Plan-dependent facts:

- Set separate production and preview environment variables, domains, access controls, and deploy protections in the two projects. Those settings are not defined by the repository layout.
- The same-origin public gateway remains part of `apps/web`. The admin browser must still call only its server-side gateway. Separate projects do not enforce those application boundaries by themselves.

## Auth0 administration

Auth0 can require MFA for every login with its `Always` policy. At least one independent factor must be enabled. Auth0 Universal Login can use post-login Actions to select factors or impose a role-based step-up challenge. Customized factor selection requires Universal Login and the tenant setting that enables MFA Actions. The accepted design can therefore require MFA for all admin access without giving application code the MFA decision.

Do not place the approved group in a custom claim named `groups`. Auth0 reserves `groups`, so a colliding claim is not added. Add the minimum approved-group data through a login Action in a collision-resistant namespaced access-token claim, `https://platform.example/admin_groups`. This is the canonical claim name cited throughout the documentation. Auth0 reserves `groups`, limits custom-claim payloads to 100 KB, and requires an API audience to receive custom claims in a JWT access token. The admin gateway must validate the token and map the exact approved value to super-admin. For super-admin principals, every permission is granted. For ordinary active administrators, the gateway proceeds to apply the named grants in the database permission registry; it does not reject an active administrator solely because it lacks the super-admin claim.

Sources: [Auth0 MFA](https://auth0.com/docs/secure/multi-factor-authentication/enable-mfa), [MFA Actions](https://auth0.com/docs/secure/multi-factor-authentication/customize-mfa/customize-mfa-selection-universal-login), [custom claims](https://auth0.com/docs/secure/tokens/json-web-tokens/create-custom-claims), and [profile metadata](https://auth0.com/docs/manage-users/user-accounts/metadata).

Plan-dependent facts:

- The authoritative source of the approved group, its immutable identifier, and the Action that derives the namespaced claim remain to be selected. `app_metadata` is appropriate for access data because a logged-in user cannot edit it, but it is not itself a group integration.
- Decide whether `Always` MFA is sufficient or whether super-admin operations need a second, action-triggered challenge. Use a factor available to every administrator.

## Cloud Run gRPC and the mTLS edge

Cloud Run supports unary and streaming gRPC. For streaming RPCs and gRPC metadata, configure the Cloud Run service for HTTP/2. The Go server must listen on the Cloud Run `PORT`. Cloud Run terminates client connections at its managed load balancer. A streaming RPC counts as one concurrent request, and clients need retry behavior because scale-in closes backend connections with `GOAWAY`.

The accepted separate mTLS gateway is feasible without adding a self-managed proxy. A Google Cloud external Application Load Balancer supports mTLS on its target HTTPS proxy. A serverless NEG can route that load balancer to Cloud Run. Use a trust configuration and a `ServerTLSPolicy` with `REJECT_INVALID`; require leaf certificates with `clientAuth` extended key usage. The load balancer can send the verified certificate fingerprint and selected certificate fields to the backend in custom headers. Restrict Cloud Run ingress to `internal-and-cloud-load-balancing` so internet traffic cannot bypass the load balancer through the default service URL.

Sources: [Cloud Run gRPC](https://cloud.google.com/run/docs/triggering/grpc), [Cloud Run ingress](https://cloud.google.com/run/docs/securing/ingress), [Application Load Balancer mTLS](https://cloud.google.com/load-balancing/docs/mtls), and [serverless NEGs](https://cloud.google.com/load-balancing/docs/negs/serverless-neg-concepts).

Critical limitation. The Application Load Balancer does not perform certificate revocation checks. Certificate rotation alone does not revoke a compromised, otherwise valid device certificate. The proof gate must select and demonstrate a revocation control, such as short-lived certificates plus a control-plane deny list keyed by the verified certificate fingerprint or serial number. The control plane must trust these headers only after Cloud Run ingress blocks direct requests.

Plan-dependent facts:

- Choose a global or regional external load balancer, a private CA, certificate lifetime, identity fields, and the deny-list propagation target.
- Run a real device-client test through the load balancer. It must prove HTTP/2 gRPC leasing, renewed certificates, rejected certificates, loss recovery, and cost. Serverless NEG backend timeout behavior and connection limits need load testing against the selected RPC mix.

## Upstash Redis coordination

Use Upstash only for reconstructable, short-lived scheduler coordination and provider-budget state. The selected plan must accommodate the expected command rate, storage, bandwidth, request size, and replication fan-out. Free has a 250 MB data limit, 10 GB bandwidth limit, and 500,000 commands per month. Pay-as-you-go bills commands and replicated writes in each read region. Fixed plans use storage, bandwidth, and throughput limits instead.

The current first paid tiers limit requests to 10 MB and throughput to 10,000 commands per second. Requests above the request-size limit fail. With a fixed plan, writes can be blocked if storage limits are reached and auto-upgrade is disabled. Upstash documents persistence, but current global replication is not strongly consistent. Do not use cross-region reads as the authority for lease exclusivity. Keep the authoritative lease and completed-interval records in Turso. Use expiry and idempotent reconciliation so Redis loss, throttling, or a stale read cannot create durable incorrect state.

Multi-zone HA, encryption at rest, and an uptime SLA require the paid Prod Pack or Enterprise. These are not included in the basic plan.

Sources: [Upstash Redis plans and limits](https://upstash.com/pricing/redis) and [Upstash Redis quickstart](https://upstash.com/docs/redis/overall/getstarted).

## Turso recovery and independent exports

Turso PITR creates automatic recovery points at `COMMIT`. Its recovery window depends on the plan: 24 hours on Free, then 10, 30, or 90 days for Developer, Scaler, and Pro. A PITR restore creates a new database. It needs a new connection string and, unless a group token is used, a new token. PITR cannot restore a deleted database. Paid-plan deleted-database recovery is a separate five-day facility.

`turso db export` can write a current-generation snapshot to a SQLite file. Turso warns that the result may not include the latest changes. The backup job must therefore record the export generation, completion time, checksum, and reconciliation result before uploading to R2. The recovery drill must prove import and application cutover, not only download an export.

Sources: [Turso point-in-time recovery](https://docs.turso.tech/features/point-in-time-recovery) and [`turso db export`](https://docs.turso.tech/cli/db/export).

Plan-dependent facts:

- Choose a Turso plan whose PITR window supports the 24-hour recovery point objective with margin. The accepted R2 export remains the independent recovery copy.
- Select the export schedule, consistency check, encryption key custody, and cutover procedure. The Turso export documentation does not promise a fully current transactional snapshot.

## R2 backup retention and encryption

R2 exposes an S3-compatible API. R2 encrypts every object and metadata at rest with Cloudflare-managed AES-256-GCM keys, and transfers use TLS. This is provider-managed encryption, not a stated customer-managed-key feature. Encrypt backup archives in the backup job when the recovery requirement needs exclusive control of the encryption key or recovery outside Cloudflare's account.

R2 bucket locks can block deletion and overwrites for a duration, until a date, or indefinitely. A lock takes precedence over lifecycle deletion. R2 lifecycle rules can delete objects by age and usually remove an eligible object within 24 hours. Use a versioned object key, for example an immutable generation and checksum, then apply a bucket-lock retention period that exceeds the recovery window. Use lifecycle deletion only after that period. Do not claim exact deletion timing from a lifecycle rule.

Sources: [R2 S3 API](https://developers.cloudflare.com/r2/api/s3/api/), [R2 data security](https://developers.cloudflare.com/r2/reference/data-security/), [bucket locks](https://developers.cloudflare.com/r2/buckets/bucket-locks/), and [object lifecycles](https://developers.cloudflare.com/r2/buckets/object-lifecycles/).

Plan-dependent facts:

- Set retention periods, the backup-key scheme, and permissions for the restore identity. Test that a compromised backup writer cannot overwrite a locked completed export.

## Release provenance and immutable workload selection

GitHub Actions can attest Windows binaries and OCI images with `actions/attest`. The workflow needs `id-token: write`, `contents: read`, and `attestations: write`. An image also needs `packages: write`. The attestation subject is the fully qualified image name without a tag plus the SHA-256 image digest. `docker/build-push-action` exposes that digest as an output.

GHCR supports OCI images, and pulling `ghcr.io/<namespace>/<image>@sha256:<digest>` selects an exact image. The signed workload catalog must store that digest, not a mutable tag. Before the runner gets a pull credential, the control plane must verify the digest-specific attestation with a pinned repository and workflow policy. An attestation establishes provenance and integrity linkage. GitHub explicitly does not describe it as a guarantee that the workload is safe.

Sources: [GitHub artifact attestations](https://docs.github.com/en/actions/concepts/security/artifact-attestations), [attesting binaries and images](https://docs.github.com/en/actions/how-tos/secure-your-work/use-artifact-attestations/use-artifact-attestations), and [GHCR digest pulls](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry).

Plan-dependent facts:

- Verify the selected Windows OCI runtime can pull the chosen GHCR image and layers during the managed-device proof gate. The cited GHCR material does not prove a selected Windows runtime's compatibility.
- Define the trusted repository, workflow identity, branch or tag policy, signer verification command, retention, and failure handling. A digest is immutable selection, not automatic admission control.

## Windows runner startup and OCI proof gate

Windows supports per-user logon startup through `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`. A `Run` entry starts at each user logon. It has a 260-character command-line limit, unspecified ordering, may be delayed by the system, and does not run in Safe Mode by default. Use a short, stable launcher command. The launcher must keep cancellation and disable state in user-owned storage, because startup timing is not guaranteed.

Microsoft documents Windows container-host support for Windows 10 and 11 Pro or Enterprise, not Home. Hyper-V isolation requires the Hyper-V role. A VM host that uses Hyper-V isolation needs nested virtualization, at least 4 GB of RAM, a supported virtualization-capable processor, and two virtual processors. These constraints rule out promising the accepted OCI workload feature to every unmanaged Windows device before the managed-device proof gate.

Sources: [Windows Run keys](https://learn.microsoft.com/en-us/windows/win32/setupapi/run-and-runonce-registry-keys) and [Windows container requirements](https://learn.microsoft.com/en-us/virtualization/windowscontainers/deploy-containers/system-requirements).

Plan-dependent facts:

- Select the OCI runtime, its distribution and update channel, image OS family, isolation mode, privilege model, and required Windows editions. Microsoft describes host requirements, not an endorsed per-user OCI runtime package.
- Prove the complete lifecycle on the managed pilot. That includes non-administrator installation where intended, user-logon startup, resource isolation, cancellation, process and file cleanup, rollback, and clean disablement.

## Tauri shared frontend and native runner boundary

Tauri is frontend-agnostic but acts as a static web host. Its official configuration requires static site generation, a single-page application, or classic multi-page output; it does not natively support server-side rendering. The accepted design can therefore share React client components, shadcn/Coolicons/Motion code, and static assets between Next.js and Tauri, but it cannot share Next.js route handlers, server actions, SSR-only components, cookies, or Vercel APIs. `packages/public-ui` must remain free of those imports. Tauri recommends Vite for SPA frameworks; each shell may choose its static packaging as long as it consumes the same component sources.

Source: [Tauri frontend configuration](https://v2.tauri.app/start/frontend/).

Tauri supports bundling external binaries as sidecars through `externalBin`, with per-target-triple artifacts and explicit shell capabilities for execution or spawning. The Windows runner proof must choose between a Tauri-managed runner sidecar and a separately installed per-user Rust runner process. In either case, runner IPC and lifecycle commands are allowlisted, and closing the WebView cannot silently disable or orphan scheduled work. Tauri's sidecar mechanism does not prove the OCI runtime, Windows startup, cleanup, or cancellation requirements; those remain managed-pilot evidence.

Source: [Tauri sidecar embedding](https://v2.tauri.app/develop/sidecar/).

Plan-dependent facts:

- Prove the shared static component bundle, native `JobsGateway`, local `SaveStore`, accessibility, reduced motion, offline behavior, and Windows runner lifecycle IPC on the managed pilot.
- Prove Tauri Mobile packaging and behavior before Android uses the same bundle. Failure replaces only the shell adapter, not the API or privileged runner decisions.

## PostHog telemetry privacy

PostHog can discard stored client IP addresses at the organization or project level. Discarding IP does not disable GeoIP enrichment by itself. GeoIP can still add city-level properties. Disable that transformation, or set `$geoip_disable: true` on an event, if it would retain more precision than the accepted coarse-region policy permits. The telemetry producer should send an explicit allowlist of operational properties. It must never send raw IP addresses, identifiers, paths, payloads, credentials, or values that can reconstruct them.

Disable autocapture for the web applications unless an explicitly reviewed allowlist needs it. PostHog autocapture can collect clicks, input changes, form submissions, DOM snapshots, exceptions, and session-replay data. Client-side `before_send` can remove web event properties before transmission. Session replay can mask all inputs and text by default, but mobile replay cannot selectively unmask elements. The accepted runner telemetry should use explicit server or native SDK events, not browser autocapture or replay.

Sources: [PostHog privacy controls](https://posthog.com/docs/privacy), [data-collection controls](https://posthog.com/docs/privacy/data-collection), and [event capture](https://posthog.com/docs/product-analytics/capture-events).

Plan-dependent facts:

- Select the PostHog region, project retention controls, deletion workflow, access roles, and consent position for public web telemetry. Privacy configuration cannot make a disallowed event safe after it has been sent.
