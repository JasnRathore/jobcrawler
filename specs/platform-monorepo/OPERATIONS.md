# Platform operations

## Deployment boundary

| Component | Deployment | Public exposure | Stateful dependency |
|---|---|---|---|
| Public web | Vercel | Public HTTPS | Control-plane public API |
| Admin web | Vercel | Admin domain only | Auth0 and admin gateway |
| Public control-plane entrypoint | Cloud Run from the shared Go image | Public JSON and exact certless `Enroll` RPC through public HTTPS gateway | Turso jobs data, enrollment control data, and public rate-limit state |
| Admin control-plane entrypoint | Cloud Run from the shared Go image | Admin gRPC through public HTTPS gateway, Auth0 and active-admin grant required | Auth0 validation and control data |
| Runner control-plane entrypoint | Cloud Run from the shared Go image | Non-enrollment runner gRPC through mTLS gateway only | Turso control/jobs data, Upstash, and managed key service |
| mTLS gateway | Google Cloud external Application Load Balancer candidate, selected by proof gate | Runner gRPC only | Device certificate authority, trust configuration, and runner Cloud Run origin |
| Control data | Turso | Control plane only | Versioned migrations and backups |
| Jobs data | Turso | Control plane only | Versioned migrations and backups |
| Coordination | Upstash Redis | Control plane only | Rebuilt from control data after restart |
| Backup store | Cloudflare R2 | Backup job and restore tooling only | Encrypted exports and manifests |

The proof gate selects the mTLS gateway only if it can validate device mTLS, preserve gRPC behavior, forward verified certificate identity to the control plane, and meet the approved monthly cost ceiling. The leading candidate is a Google Cloud external Application Load Balancer with a serverless network endpoint group to Cloud Run.

The proof must configure runner Cloud Run ingress as `internal-and-cloud-load-balancing`. Otherwise a caller could bypass gateway certificate checks through the Cloud Run URL and forge the gateway header. The public and admin entrypoints use distinct gateway routes and do not accept runner identity headers. The gateway does not perform certificate revocation checks. The proof therefore needs short-lived certificates plus a control-plane deny list keyed by verified certificate serial number or fingerprint.

The Vercel public gateway calls the public HTTPS route. It forwards no user identity. The Vercel admin gateway calls the admin gRPC route with an Auth0 access token in gRPC metadata. The admin entrypoint validates the token itself. It does not trust a Vercel assertion header. The runner gateway accepts only mTLS gRPC and strips all client-supplied `X-Platform-Mtls-*` headers before it adds verified identity headers.

## Configuration ownership

The repository stores configuration names and validation rules. Deployments store values in their secret manager or deployment configuration. A client never receives the values marked server-only.

| Configuration | Owner | Consumer | Secret | Required before production |
|---|---|---|---|---|
| `AUTH0_DOMAIN`, audience, and namespaced approved-group claim | Control-plane deployment | Admin gateway | No | Yes |
| `SUPER_ADMIN_GROUP_ID` | Secret manager | Admin control-plane entrypoint | Yes | Yes |
| Auth0 client and secret | Vercel admin deployment | Admin gateway | Yes | Yes |
| Turso control and jobs credentials | Secret manager | Control plane | Yes | Yes |
| Upstash Redis URL and token | Secret manager | Control plane | Yes | Yes |
| R2 bucket, archive-encryption keys, and storage credentials | Secret manager | Backup job | Yes | Yes |
| Artifact verification identity | GitHub and control plane | CI and control plane | Yes | Yes |
| Certificate authority configuration | mTLS-gateway deployment | Gateway and enrollment module | Yes | Yes |
| Provisioning-token issuer and managed-pilot inventory | Secret manager | Enrollment module and installation tooling | Yes | Yes |
| Initial admin OIDC subject and one-time bootstrap token | Secret manager and deployment configuration | First-admin CLI | Yes | Yes |
| Policy signing-key reference and active key version | Managed key service selected by proof gate | Control-plane policy signer and runner verifier | Yes | Yes |
| Cursor active/decrypt-only key references and rotation schedule | Secret manager for keys; control data for versions | Public API | Yes | Yes |
| Backup archive wrapping-key service and active key version | Managed key service selected by proof gate | Backup job and restore tooling | Yes | Yes |
| Provider budget, cooldown, lease, and payload limits | Control data | Scheduler | No | Yes |
| Runner resource, enrollment, protocol, and quarantine policy | Control data | Runner and enrollment module | No | Yes |
| Public API HTTPS origin and Tauri IPC command allowlist | Client deployment and Tauri capabilities | Next.js/Tauri `JobsGateway` adapters | No | Yes |
| PostHog project key | Client deployment | Web, admin, and runner | No | Optional |

## Backup and recovery

The backup job encrypts each archive with a fresh 256-bit AES-GCM data-encryption key. It wraps that key with the active customer-managed key in the selected managed key service. It stores the ciphertext, nonce, wrapped data key, encryption-key version, and SHA-256 digest in the immutable backup object and manifest. Each backup manifest contains the database role, export generation, export completion time, source migration version, object digest, encryption-key version, and restore-tool version. The backup job verifies an object digest after upload before marking the backup complete.

Turso export can omit the newest changes. The backup job must run the documented reconciliation check before it calls an export recoverable. The reconciliation check:

1. Records the source export generation immediately before export and compares the exported generation and checksum against it.
2. Verifies the exported schema version matches the same plane's migration ledger at that generation.
3. For a `control` manifest, compares source and export counts at the recorded generation for `admins`, `devices`, `leases`, `provider_budget_windows`, `provider_permits`, `result_receipts`, and `outbox_events`.
4. For a `jobs` manifest, compares source and export counts at the recorded generation for `companies`, `jobs`, `job_provenance`, and `job_ingest_receipts`. A manifest never mixes tables from the other plane.
5. Records each compared count, export lag, and pass/fail result in that plane's manifest. It marks the export recoverable only when all checks for that plane pass; newer source rows after the recorded generation are reported as lag, not treated as export corruption.

R2 object keys include immutable export generation and checksum. R2 bucket locks protect completed exports for longer than the recovery window. Lifecycle deletion starts only after the lock retention period. Restore identity and backup writer use separate credentials.

The recovery point objective is 24 hours. The recovery time objective is four hours. Each quarter, the team restores a non-production copy and records these checks:

1. The selected backup decrypts with the documented key version.
2. Ordered migrations identify the restored schema version.
3. The restored control and jobs data pass integrity checks.
4. The restored public API returns expected fixture results through the deployed public gateway.
5. Audit-chain verification reaches the last signed checkpoint.
6. The measured recovery time and recovered timestamp meet the objectives.
7. The recovered deployment uses the restored connection string and returns a healthy readiness result before the drill ends.

The drill cannot mutate production data. A failed drill creates an audit event and blocks claims that the recovery objectives are met.

## Backup cutover

Control-plane cutover swaps the active Turso connection string from the primary to the restored backup while leases may be active. Jobs-plane cutover restores the jobs database and replays any unprocessed outbox events. The combined cutover procedure:

1. Quiesce the scheduler: stop issuing new leases and permits; let in-flight leases complete or expire.
2. Verify the restored control-plane backup passes all reconciliation checks (section "Backup and recovery").
3. Verify the restored jobs-plane backup passes all reconciliation checks, including row counts for `companies`, `jobs`, and `job_provenance`.
4. Point both planes at their restored connection strings in one atomic config switch.
5. Replay outbox events where `control_plane_committed=true` and `jobs_plane_committed=false` (`DATA_MODEL.md`), applying each result receipt to the jobs plane until every committed receipt is mirrored.
6. Run a health check: public API returns fixture results, admin API authenticates, runner mTLS gateway accepts device certificates.
7. Resume the scheduler: reissue permits and leases from the restored durable state.
8. If any step fails, roll back both planes to their previous connection strings and record an audit event. Cutover is not considered complete until the health check passes and all outbox events are drained.

Split-state protection: the control plane rejects writes when either plane is outside the release manifest's declared minimum and maximum supported schema version for that plane. A cutover that leaves a plane outside its declared range is blocked until migrations align it.

## Release operations

Protected GitHub Actions workflows create every runnable artifact. The workflow must:

1. Build the Windows installer and workload image.
2. Produce provenance and an artifact attestation.
3. Sign the installer and publish an immutable workload digest to GHCR.
4. Publish a release manifest that maps version to installer digest, workload digests, protocol floor, and migration compatibility.
5. Require `releases.approve` before a staged release enters the canary ring.

The runner downloads an update only after its active workload finishes or is cancelled. The runner verifies the signed manifest and artifact digest before installation. It reports the old and new version. The control plane uses the report for canary health evaluation. The workload catalog verifies the repository, workflow identity, and image-digest attestation before it issues a registry pull credential. The protected workflow identity is `repo:<owner>/<repository>:ref:refs/tags/<release-tag>`. The verifier accepts only the repository configured in control data and a release tag that matches the manifest version. An attestation proves provenance linkage. It does not prove workload safety.

## Policy and cursor signing

For runner, provider, and proxy-source policies, the control plane converts the contract document to protocol-buffer JSON, serializes that JSON with RFC 8785 JSON Canonicalization Scheme, hashes the UTF-8 bytes with SHA-256, and signs the digest with Ed25519 using the active managed policy-signing key. The stored `signature_key_version` identifies the verification key. Administrators submit document fields only; the control plane owns canonicalization and signing. The managed key service and rotation procedure are proof-gated choices.

A runner verifies the Ed25519 signature, key version, policy version, and expiry before accepting a policy. It rejects an unknown key version, invalid signature, expired policy, or unsupported document. Public verification keys contain no private key material.

Cursor encryption keys are distinct from policy-signing keys. Only the active cursor key encrypts new cursors. Rotation moves the previous key to `decrypt_only` until every cursor it could have issued has expired, then to `retired`. A retired key cannot decrypt new requests and its secret reference is destroyed under the approved rotation schedule.

## Operational limits

The following limits must be concrete configuration before production. The design does not invent values for them:

- Public API request and search-result limits.
- Admin command request-size and timeout limits.
- Runner heartbeat, long-poll, certificate, and lease durations.
- Maximum provider payload size and failed-payload sample count.
- Provider request budgets, route cooldowns, and stop thresholds.
- Runner CPU, memory, disk, network, concurrency, and update-ring caps.
- Canary size, observation window, and failure thresholds.
- Device trust and quarantine thresholds.
- R2 retention schedule, per-plane backup export schedule, and archive-key rotation schedule. The schedule must demonstrate the 24-hour RPO with measured export lag.
- Cursor-key and policy-signing-key rotation schedules.
- Cloud Run and mTLS-gateway monthly cost ceiling.
- Upstash command rate, storage, bandwidth, request-size, and replication limits.

The proof-gate reports propose values from observed data. A permitted administrator approves each policy version before it applies to runners. Upstash global replication is not strongly consistent. Cross-region Redis reads cannot decide lease exclusivity.

## Telemetry and retention

PostHog receives pseudonymous lifecycle events. Events include release version, runner health, resource use, network class, coarse region, work type, and outcome. Events exclude raw IP addresses, browser identifiers, file paths, provider responses, credentials, and Turso details.

Disable PostHog web autocapture and session replay unless a reviewed allowlist needs them. Configure IP discard. Disable GeoIP enrichment, or set `$geoip_disable: true`, when its location detail exceeds coarse region.

The control plane retains immutable audit events for seven years. It retains runner logs and telemetry for 90 days unless an investigation explicitly preserves them. Backup manifests follow the backup retention policy. Raw failed provider samples expire after seven days.
