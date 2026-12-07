# Platform interfaces

## Purpose

This reference defines who calls each interface, which data crosses it, and which component owns the result. `ARCHITECTURE.md` defines the system. The contract files cited below are authoritative for wire shapes; this document defines their behavior.

## Interface classes

| Interface | Caller | Callee | Encoding | Authentication | Data allowed |
|---|---|---|---|---|---|
| Public jobs API | Public web gateway | Public Cloud Run entrypoint | JSON over HTTPS | Anonymous rate limit | Search input and catalog results |
| Bootstrap enrollment | Windows installer | Public Cloud Run entrypoint, exact `Enroll` route only | Protobuf gRPC over HTTPS | Single-use provisioning token and signed installer attestation | Enrollment request and initial device certificate |
| Admin API | Admin server gateway | Admin Cloud Run entrypoint | Protobuf gRPC over HTTPS | Auth0 access token and permission check | Administrative reads and mutations |
| Runner API | Windows runner | mTLS gateway and runner Cloud Run entrypoint | Protobuf gRPC over mTLS | Device certificate and lease credential | Rotation, policy, leases, progress, results, and updates |
| Registry API | Windows runner | GHCR | OCI distribution API | Lease-scoped credential | Assigned image digest only |
| Provider API | Workload container | Supported job-board provider | Provider HTTP API | No platform credential | Approved provider request and response |
| Backup API | Backup job and restore tooling | Turso and Cloudflare R2 | Provider APIs | Service credentials | Encrypted database exports and manifests |

The public HTTPS gateway routes `/v1/*` only to public JSON handlers and the exact `/platform.runner.v1.EnrollmentService/Enroll` path only to the enrollment handler. It exposes no other runner RPC. The public entrypoint implements both handlers from the shared Go image. The runner entrypoint exposes `RotateCertificate` and all non-enrollment runner RPCs only through the mTLS gateway with Cloud Run ingress `internal-and-cloud-load-balancing`.

No browser calls the runner API. No runner calls Turso or R2. No public interface accepts a provider URL, raw query, device identifier, or administrative request.

## Public jobs API

The public API exposes catalog reads only. The web application calls it through its same-origin server gateway. The gateway owns cache headers, rate limits, request-size limits, and error translation. [`contracts/public-api.v1.schema.json`](contracts/public-api.v1.schema.json) is the authoritative OpenAPI 3.0.3 request and response contract. It requires no API key or user identity.

```text
GET /v1/jobs
  query: q, location, provider, employment, workplace,
         posted_after, posted_before, details, cursor
  response: 200 JobSearchPage | 400 ErrorResponse | 429 ErrorResponse | 500 ErrorResponse | 503 ErrorResponse

GET /v1/jobs/{provider}/{company_slug}/{job_id}
  response: 200 Job | 404 ErrorResponse | 400 ErrorResponse | 500 ErrorResponse | 503 ErrorResponse

GET /v1/providers
  response: 200 ProviderListResponse | 429 ErrorResponse | 500 ErrorResponse | 503 ErrorResponse
```

The API accepts only `ashbyhq`, `greenhouse`, `lever`, `levereu`, and `workable`. `q` has at most 200 characters and performs Unicode case-folded substring matching against normalized title and company name. `location` has at most 120 characters and matches normalized location the same way. `employment` and `workplace` each have at most 80 characters and match their respective normalized fields; neither is enum-constrained. `posted_after` and `posted_before` are inclusive UTC `YYYY-MM-DD` bounds. `details` is exactly `true` or absent. The service rejects unknown parameters, invalid dates, invalid booleans, duplicate single-value parameters, and oversized values with `invalid_argument`.

The schema defines public error codes `invalid_argument`, `not_found`, `unauthorized`, `forbidden`, `internal`, `unavailable`, and `rate_limited`. Anonymous callers can receive `rate_limited`; the administrative codes are reserved for gateway failures and do not imply a public account system.

Search order is `first_published` descending, then `title` ascending with Unicode case-folding, then `(provider, company_slug, job_id)` ascending. A page contains at most 20 jobs. The service encrypts the final result's complete sort key, filter fingerprint, expiry, and key identifier with the active AES-256-GCM cursor key and base64url-encodes the authenticated ciphertext. It rejects a changed-filter, expired, malformed, or invalid-authentication-tag cursor.

`cursor_key_versions` identifies the active encryption key and prior decrypt-only keys. Encryption uses only the active key. Decryption tries the identified active or decrypt-only key until the cursor expiry. Rotation never invalidates an otherwise unexpired cursor. The secret reference and rotation schedule are deployment configuration in `OPERATIONS.md`.

Search excludes unavailable jobs. `GET /v1/jobs/{provider}/{company_slug}/{job_id}` returns a retained unavailable record with `availability = unavailable`; it returns `404` only when no retained record exists. The full key is required because a provider job ID is not globally unique. `description` is included only when `details=true`.

Public saves are never API data. Each web, Windows, and Android installation stores saves locally behind the shared `SaveStore` interface. The Next.js web shell calls the API through its same-origin server gateway. Tauri shells use a native `JobsGateway` command allowlisted to the configured public API HTTPS origin; it sends the same anonymous request fields and receives the same public schemas without CORS dependence, Next.js server APIs, or privileged credentials.

## Admin API

The admin application has no direct browser-to-gRPC channel. Its server gateway validates the Auth0 session, then makes a gRPC request with the Auth0 access token. The admin Cloud Run entrypoint validates issuer, audience, signature, expiry, subject, the namespaced group claim, and the active `Admin` record. It derives actor and permissions itself and ignores client-supplied `RequestMeta.actor_id`, `actor_email`, and `permissions`. The authoritative wire contract is [`contracts/admin/v1/admin.proto`](contracts/admin/v1/admin.proto).

Each administrative command carries a client-generated `request_id`. The control plane stores the first completed command result for that actor and request ID in `admin_requests`. A retry with the same body returns the stored result; a different body with the same key fails.

| Capability | Read permission | Mutation permission | Mutation result |
|---|---|---|---|
| Administrators and grants | `admins.manage` | `admins.manage` | Create, list, disable, grant, or revoke |
| Devices and runners | `devices.read` | `devices.quarantine` | Block, unblock, quarantine, restore, or retire |
| Dispatch and runner policy | `runners.dispatch` | `runners.dispatch` | Create, activate, or supersede signed runner policy |
| Campaigns | `campaigns.manage` | `campaigns.manage` | Create, activate, pause, resume, stop, archive, or delete draft |
| Provider and proxy policy | `campaigns.manage` | `campaigns.manage` | Create and activate provider or proxy-source policy |
| Provider budget policy and ledger | `campaigns.manage` | `campaigns.manage` | Create, supersede, activate, or read budget policy |
| Provider state | `campaigns.manage` | `campaigns.manage` | Stop or resume provider |
| Releases | `releases.approve` | `releases.approve` | Approve, start/pause canary, halt, promote, or roll back |
| Backup and recovery | `data.recover` | `data.recover` | Create backup, validate restore, approve cutover, record drill |
| Audit log and checkpoints | `audit.read` | none | Read events and verify checkpoints |
| Telemetry | `telemetry.read` | none | Read aggregate operational telemetry |

Super-admin has every listed permission. An ordinary admin receives none until a grant exists. Unknown permissions and permissions outside this registry are denied.

## Runner protocol

The authoritative runner contract is [`contracts/runner/v1/runner.proto`](contracts/runner/v1/runner.proto). Generated Go and Windows bindings come from that source.

```text
EnrollmentService
  Enroll(EnrollmentRequest) -> EnrollmentResponse                 // public HTTPS entrypoint, no mTLS
  RotateCertificate(CertificateRotationRequest)
    -> CertificateRotationResponse                                // mTLS runner entrypoint

RunnerService
  GetConfiguration(RunnerConfigurationRequest) -> RunnerConfiguration
  PollLease(LeasePollRequest) -> LeasePollResponse
  AcceptLease(LeaseAcceptance) -> ActiveLease
  ReportProgress(ProgressReport) -> Acknowledgement
  ReportResult(ResultReport) -> Acknowledgement
  CancelLease(CancelLeaseRequest) -> Acknowledgement
  Heartbeat(HeartbeatRequest) -> Acknowledgement

ProviderPermitService
  AcquireRequestPermit(PermitRequest) -> PermitResponse

UpdateService
  GetEligibleRelease(ReleaseQuery) -> ReleaseQueryResponse
  ReportUpdate(UpdateReport) -> UpdateReportResponse
```

Every RPC response carries `ErrorEnvelope` with a stable code, safe message, request ID, retryable flag, and optional retry deadline. Success uses `ERROR_CODE_OK`.

### Identity and idempotency

Every authenticated runner request carries `protocol_version`, `request_id`, `device_id`, and `sent_at_unix_ms` in `RequestMeta`. After enrollment the request key is `(device_id, request_id)` and the completed result body is stored in `runner_requests`. The same key and body returns the stored result; a different body with that key fails.

`Enroll` has no device ID or client certificate. Its request key is `(provisioning_token_hash, request_id)` in `enrollment_requests`. The enrollment handler checks that record before consuming the token. A lost response can be retried with the same token, request ID, and body after consumption because the stored response is returned. A consumed token cannot enroll a different device or serve a different enrollment request.

After enrollment, the mTLS gateway strips inbound `X-Platform-Mtls-*` headers and adds exactly `X-Platform-Mtls-Verified: 1`, `X-Platform-Mtls-Serial`, and `X-Platform-Mtls-SHA256`. Direct Cloud Run ingress is blocked, so the control plane rejects absent, duplicated, malformed, or untrusted gateway identity. Lease-related requests carry `lease_id` and the lease credential. The control plane checks credential, lease, device, protocol version, policy version, provider state, certificate deny list, and verified certificate identity before acting.

### Lease acceptance and execution

`PollLease` is outbound long polling. A `LeaseOffer` contains an unguessable offer token and expiry plus all execution fields. `AcceptLease` atomically verifies the offer-token hash, device, offer expiry, device eligibility, and provider eligibility, changes `offered` to `active`, and returns `ActiveLease`. A retry of the same accepted request returns the stored `ActiveLease`; it cannot activate a second lease. An expired offer returns to pending. A runner receives no work when disabled, blocked, quarantined, outdated, offline, retired, or outside release and policy conditions. Long polling has a server-configured deadline and client retry with jitter. Cloud Run `GOAWAY` during scale-in is a reconnectable transport failure.

`RefreshLease` contains one provider and company. `RangeLease` contains disjoint half-open candidate intervals; for `[start, end)`, start is included and end is excluded. The scheduler reissues only uncompleted differences.

Every `ActiveLease` is self-contained for execution and contains:

```text
lease_id, kind, issued_at_unix_ms, expires_at_unix_ms
policy_version, workload_digest
registry_credential, registry_credential_expires_at_unix_ms
lease_credential, lease_credential_expires_at_unix_ms
provider, provider_policy_version, signed provider policy
provider_budget_epoch_start_unix_ms
egress_allowlist, max_payload_bytes
intervals (range leases), company_slug (refresh leases)
```

The runner must call `AcquireRequestPermit` before every provider request with the lease ID and credential. The control plane selects the provider's current open budget window; a lease's initial epoch does not constrain later permits. The returned permit identifies the authoritative epoch and authorizes exactly one request. The lease never contains a Turso endpoint or token, permanent registry token, proxy credential, arbitrary URL, or another device's data.

### Result handling and provider signals

A `ResultReport` carries one permit ID, the raw response or an empty payload for transport failures, SHA-256 digest, retrieval time, completed intervals, `ResultOutcome`, `ProviderSignal`, and HTTP status. The signal mapping is normative:

| ProviderSignal | HTTP status / condition | Scheduler behavior |
|---|---|---|
| `OK` | Successful provider response | Parse and ingest |
| `NOT_FOUND` | `404` | Record normal not-found observation |
| `RATE_LIMITED` | `429` | Apply route cooldown; count repeated evidence toward provider cooling |
| `UNAUTHORIZED` | `401` | Stop provider |
| `FORBIDDEN` | `403` | Stop provider |
| `NOT_ACCEPTABLE` | `406` | Stop provider |
| `PROXY_AUTH_REQUIRED` | `407` | Stop provider; no proxy rotation or direct fallback |
| `UNAVAILABLE_FOR_LEGAL_REASONS` | `451` | Stop provider |
| `CHALLENGE` | Recognized challenge response | Stop provider |
| `SERVER_ERROR` | `5xx` | Retryable route failure; another permit is required |
| `TRANSPORT_FAILURE` | No HTTP response | Retryable route failure; another permit is required |
| `MALFORMED_RESPONSE` | Successful status, invalid payload | Failed result; no company or job write |

Result processing follows the ownership sequence in `STATE_MODEL.md`: control receipt plus outbox, then crawler-core jobs transaction and ingest receipt, then outbox consumption and the control commit marker. A range lease may span many reports, one per provider request. The scheduler terminalizes it only when every interval is covered by a terminal receipt. The receipt and ingest key is `(lease_id, permit_id, result_sha256)`, so separate requests remain distinct even when their empty failure payloads have the same digest. Retrying the same report returns its stored outcome. A different digest for the same lease and permit after a terminal receipt requires explicit reconciliation and cannot overwrite the first accepted result.

## Error model

Every interface returns a stable code, safe message, and request ID. Administrative and runner errors also return retryability. Public HTTP errors use the public schema's code strings; Protobuf contracts use the matching enum names.

| Code | Meaning | Caller action |
|---|---|---|
| `invalid_argument` | Invalid shape or value | Fix request; do not retry unchanged |
| `not_found` | Addressed resource does not exist | Do not retry without changing the key |
| `unauthenticated` | Missing, expired, or invalid identity | Refresh identity or re-enroll |
| `permission_denied` | Authenticated caller lacks permission | Do not retry without a grant change |
| `failed_precondition` | State prevents the operation | Read current state before retrying |
| `already_exists` | Non-idempotent identity conflict | Use the existing record |
| `resource_exhausted` | Limit or provider budget prevents work | Wait for the returned deadline |
| `aborted` | Concurrency conflict prevented commit | Retry with the same request ID |
| `unavailable` | Transient service or network failure | Retry with caller backoff |
| `internal` | Unexpected service failure | Retry only when marked retryable |

## Contract compatibility

The service supports the current protocol version and previous two versions. New fields are optional until every supported runner can ignore them. A required semantic change needs a new message or RPC. A runner below the configured protocol floor receives `RunnerBlocked` and is quarantined after the grace period.

Public HTTP contracts version the base URL (`/v1`). Protobuf contracts version packages. A fixture suite proves that generated TypeScript and Go clients decode identical valid and invalid examples, and the CI contract job compiles both Protobuf sources and validates the OpenAPI document.
