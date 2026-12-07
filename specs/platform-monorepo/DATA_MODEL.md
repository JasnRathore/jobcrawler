# Platform data model

## Purpose

This reference defines the durable records required by the control and jobs data planes. `packages/data/` owns migrations and typed data access. Application packages cannot embed schema changes or issue raw unversioned DDL. Secret values are stored only in the deployment secret manager; the tables below store hashes, ciphertext, or secret references as stated.

## Migration protocol

Each data plane has a `schema_migrations` table:

```text
version             positive integer primary key
name                unique migration name
checksum_sha256     migration-file checksum
applied_at          UTC timestamp
applied_by          release version
```

The migrator applies one ordered migration in one transaction. It first checks whether the recorded version and checksum match the source file. A mismatch halts deployment. A failed transaction records no migration row. A migration never edits a previously released file. Correct a released schema only with a new migration.

The jobs and control planes migrate independently. A release manifest declares the minimum and maximum supported schema version for each plane. Deployment stops when either target data plane is outside its own declared range. The two version numbers need not be equal.

## Control data

| Record | Key | Required fields | Idempotency and constraints |
|---|---|---|---|
| `admins` | `id` | `oidc_subject`, `state`, `created_at` | `oidc_subject` is unique. `state` is `active` or `disabled`. |
| `permission_grants` | `(admin_id, permission)` | `granted_at`, `granted_by` | Permission must exist in the registry in `INTERFACES.md`. |
| `devices` | `id` | `platform`, `public_key_digest`, `state`, `trust`, `protocol_version`, `runner_version`, `policy_version`, `blocked_from_state`, `created_at`, `last_seen_at` | `public_key_digest` is unique while the device is not retired. `state` is `pending`, `active`, `offline`, `disabled`, `blocked`, `quarantined`, or `retired`. `trust` is `unevaluated`, `trusted`, or `untrusted`. State and trust are independent: a quarantined device has `trust=untrusted`; a pending device has `trust=unevaluated`. `blocked_from_state` records the state to restore on `UNBLOCK`. |
| `device_certificates` | certificate serial | `device_id`, `fingerprint`, `expires_at`, `revoked_at` | Serial and fingerprint are unique. A revoked or deny-listed certificate cannot authenticate. |
| `runner_policies` | `version` | Resource, enrollment, protocol, heartbeat, lease, payload, and quarantine fields listed under Policy records; `signature`, `signature_key_version`, `approved_by`, `approved_at` | Immutable after approval. The control plane signs the canonical policy payload; administrators never supply a private key or a signature. |
| `workload_definitions` | digest | `workload_id`, `image_digest`, `attestation_digest`, `egress_allowlist`, `state` | Digest is immutable. Admission stores verified repository and workflow identity. |
| `campaigns` | `id` | `name`, `kind`, `provider`, `company_slug`, `range_start`, `range_end_exclusive`, `state`, `budget_policy_version`, `request_budget`, `stop_policy`, `policy_version`, `workload_digest`, `started_at`, `expires_at` | `kind` is `refresh` or `range`. A refresh campaign requires `company_slug`; a range campaign requires finite `range_start < range_end_exclusive`. `state` is `draft`, `active`, `paused`, `stopping`, `stopped`, `cancelled`, or `archived`. `request_budget` is a positive global permit ceiling. `stop_policy` is `stop_on_error` or `continue_on_error`. |
| `range_intervals` | `(campaign_id, start, end_exclusive)` | `state`, `lease_id` | Intervals are non-overlapping half-open ranges. The initial range campaign creates one interval; splits and completion updates occur in one transaction. |
| `refresh_tasks` | `(provider, company_slug)` | `campaign_id`, `state`, `priority`, `due_at` | One pending or active task per key. |
| `leases` | `id` | `kind`, `device_id`, `state`, `issued_at`, `offer_expires_at`, `offer_token_hash`, `expires_at`, `policy_version`, `provider`, `provider_policy_version`, `provider_budget_epoch_start`, `company_slug`, `lease_credential_hash`, `lease_credential_expires_at`, `registry_credential_ciphertext`, `registry_credential_expires_at` | Offer-to-active is one conditional transaction on state, offer-token hash, device, and eligibility. Token and credential secrets are returned once; only their hashes or ciphertext are durable. |
| `provisioning_tokens` | `token_hash` | `issued_at`, `expires_at`, `state`, `consumed_at`, `consumed_device_id` | `state` is `issued`, `consumed`, or `expired`. No device ID exists at issuance. Consumption, pending-device creation, and the enrollment response are committed in one transaction. A consumed token maps to exactly one device. |
| `enrollment_requests` | `(provisioning_token_hash, request_id)` | `body_sha256`, `result_body`, `result_sha256`, `completed_at` | The enrollment service checks this record before consuming a token. The same token, request ID, and body returns the stored response even after token consumption. A different request ID or body with a consumed token fails. |
| `provider_budget_policies` | `(provider, version)` | `permit_window_ms`, `max_permits_per_window`, `route_cooldown_floor_ms`, `route_cooldown_cap_ms`, `provider_cooldown_threshold`, `provider_cooldown_ms`, `job_unavailable_miss_threshold`, `approved_by`, `approved_at` | Immutable after approval. One active version per provider. Activation takes effect at the next budget-window boundary. |
| `provider_policies` | `(provider, version)` | Fields listed in `PROVIDER_POLICY.md`; `signature`, `signature_key_version`, `created_by`, `created_at` | Immutable after approval. One active version per provider. The control plane verifies the signature before runner dispatch. |
| `proxy_source_policies` | `version` | `approved_source_urls`, `refresh_interval_ms`, `maximum_source_age_ms`, `signature`, `signature_key_version`, `approved_by`, `approved_at` | Immutable after approval. A runner rejects a source not in the active signed list and a cached list older than `maximum_source_age_ms`. |
| `provider_budget_windows` | `(provider, epoch_start_unix_ms)` | `epoch_end_exclusive_unix_ms`, `policy_version`, `max_permits`, `issued_permits`, `state` | `state` is `open` or `closed`. `issued_permits <= max_permits`. One open window per provider. |
| `provider_permits` | `id` | `provider`, `epoch_start_unix_ms`, `lease_id`, `issued_at`, `expires_at`, `state` | `state` is `issued`, `reported`, or `expired`. Every permit counts from issuance. One permit authorizes one provider request; an unused expired permit stays counted. |
| `provider_states` | provider | `state`, `cooldown_until`, `stop_reason`, `rate_limit_window_start`, `rate_limit_count`, `updated_at` | `state` is `ready`, `cooling`, or `stopped`. `rate_limit_count` covers only the current `provider_cooldown_ms` observation window. |
| `result_receipts` | `(lease_id, permit_id, result_sha256)` | `device_id`, `permit_id`, `state`, `raw_payload`, `received_at`, `provider_signal`, `http_status`, `parser_outcome`, `jobs_plane_committed_at` | `state` is `received`, `parsed`, or `failed`. `provider_signal` is the enum in the runner contract. `parser_outcome` is `accepted`, `rejected`, or `failed` once parsing finishes. Raw payload is durable before the receipt response and cleared after successful parsing; failed samples expire after seven days. The digest, signal, and parser outcome are immutable after they become terminal; `jobs_plane_committed_at` may only change from null to a timestamp. |
| `outbox_events` | `id` | `(lease_id, permit_id, result_sha256)`, `event_type`, `payload`, `published_at`, `consumed_at` | Written with the result receipt in one control-plane transaction. The jobs-plane consumer commits normalized data and `job_ingest_receipts` before marking this event consumed. |
| `releases` | version | installer digest, workload digest, protocol floor and ceiling, control/jobs migration minimum and maximum, ring, state, health evidence | `state` is `staged`, `canary`, `promoted`, `halted`, `rolled_back`, or `superseded`. Only an approved staged release can enter canary. |
| `admin_requests` | `(actor_id, request_id)` | `body_sha256`, `result_body`, `result_sha256`, `completed_at` | Same key and body returns the stored result verbatim. A different body with the same key fails. |
| `runner_requests` | `(device_id, request_id)` | `body_sha256`, `result_body`, `result_sha256`, `completed_at` | Covers certificate rotation, permit acquisition, progress, result reports, cancellation, heartbeat, update reports, lease polling, lease acceptance, and configuration reads. Same key and body returns the stored result. Enrollment uses `enrollment_requests` instead. |
| `cursor_key_versions` | `key_id` | `secret_reference`, `state`, `created_at`, `retires_at` | `state` is `active`, `decrypt_only`, or `retired`. One active encryption key; unexpired cursors may use any `decrypt_only` key. |
| `audit_events` | sequence | `previous_hash`, `payload_hash`, actor, action, target, outcome, timestamp | Sequence and hash chain are append-only. |
| `audit_checkpoints` | sequence | `hash`, `signature`, `signature_key_version`, `checkpointed_at` | Signed checkpoint over all audit events through `sequence`. Verification reaches this checkpoint during recovery. |

`provider_permits`, lease transitions, result receipts, range-interval completion, and audit events are durable before their success response. Redis mirrors scheduling state and budget-window capacity only. It never becomes the source for a durable transition or provider stop state.

## Jobs data

| Record | Key | Required fields | Constraints |
|---|---|---|---|
| `companies` | `(provider, company_slug)` | `name`, `availability`, `last_verified_at` | Provider is one of the public contract enum values. |
| `jobs` | `(provider, company_slug, job_id)` | title, company name, location, listing URLs, publication time, availability, normalized payload digest, miss_count, employment_type, workplace_type, description | A normalized payload update is idempotent by key and digest. `miss_count` records consecutive provider omissions. |
| `job_provenance` | `(provider, company_slug, job_id, lease_id, result_sha256)` | source timestamp, parser version, normalized payload digest, budget_policy_version, removal_evidence | Links every accepted catalog write to the `(lease_id, permit_id, result_sha256)` control receipt without requiring a cross-plane foreign key. |
| `job_ingest_receipts` | `(lease_id, permit_id, result_sha256)` | `parser_outcome`, `committed_at` | Written in the same jobs-plane transaction as the normalized rows and provenance. A retry returns this outcome without writing duplicates. |
| `job_search_index` | implementation-owned | normalized title, company name, location, employment type, workplace type, publication time | Rebuilt from `jobs`; it has no independent source of truth. |
| `import_batches` | source fingerprint and importer version | started, completed, summary, audit event | Re-running a completed batch returns its summary. |
| `import_records` | `(batch_id, source_row_key)` | state, destination key, error | Resumes an interrupted catalog import without duplicates. |

`availability` is `available` or `unavailable`. A successful provider response that omits a known job increments `jobs.miss_count`. `provider_budget_policies.job_unavailable_miss_threshold` sets the exact miss threshold at which availability becomes `unavailable`. A removal signal can mark the job unavailable immediately. The policy version and evidence appear in `job_provenance`.

## Provider budget windows

For an active policy with `permit_window_ms = W`, window boundaries are UTC Unix milliseconds aligned to `floor(t / W) * W`. The first window for a newly activated policy starts at the next boundary after activation; the previous policy remains effective until then. A window stores the policy version used to create it and cannot change version or capacity after opening. `max_permits` equals `max_permits_per_window` from that version. Permit acquisition and increment of `issued_permits` occur in one conditional control-data transaction. Window close and the next window open also occur in one transaction. A permit cannot reference a closed window.

`provider_budget_epoch_start` on a lease records the window current when the lease was issued. It does not pin later work to that window. `AcquireRequestPermit` always selects the provider's currently open window; a lease that outlives its initial epoch continues from later windows under the same global budget. `RequestPermit.provider_budget_epoch_start_unix_ms` is the authoritative window for that request and for its permit row. `BudgetLedgerEntry.epoch_start_unix_ms` and `epoch_end_unix_ms` expose the stored window boundaries; the response's `epoch_end_unix_ms` is the stored exclusive boundary.

## Policy records

The bootstrap migration creates no active runner, provider-budget, provider, or proxy-source policy. Production dispatch is blocked until the required administrator approves each applicable policy. Numeric values are selected through the proof gates in `DECISIONS.md`; none has an implicit production default.

```text
runner_policy
  max_cpu_percent
  max_memory_bytes
  max_disk_bytes
  max_network_bytes_per_day
  max_concurrent_workloads
  heartbeat_interval_ms
  poll_deadline_ms
  certificate_lifetime_ms
  lease_offer_lifetime_ms
  lease_lifetime_ms
  max_payload_bytes
  device_protocol_floor
  enrollment_rate_limit_per_issuer
  enrollment_rate_limit_window_ms
  invalid_report_quarantine_threshold
  invalid_report_window_ms

provider_budget_policy
  provider
  permit_window_ms
  max_permits_per_window
  route_cooldown_floor_ms
  route_cooldown_cap_ms
  provider_cooldown_threshold
  provider_cooldown_ms
  job_unavailable_miss_threshold
```

Enrollment succeeds only with an unexpired unconsumed token, a valid signed installer attestation for a cataloged installer digest, a valid device public key, and an issuer rate count below `enrollment_rate_limit_per_issuer` within `enrollment_rate_limit_window_ms`. The device begins as `pending` with `trust=unevaluated`. It becomes `active` with `trust=trusted` after those checks and a successful first authenticated heartbeat. Failed checks leave the device pending or quarantined according to the failure; the exact thresholds above are approved policy values.

The policy parser rejects zero, negative, overflow, and cross-field-invalid values. It publishes an exact policy version to the runner. The runner rejects an unsigned, unknown, expired, or unsupported policy.
