# Platform state model

## Purpose

This reference assigns one owner to every mutable platform state. A component can request a state change, but only the owner commits it. Record fields and value domains are defined in `DATA_MODEL.md`; wire representations are defined by the contracts in `INTERFACES.md`.

## State ownership

| State | Owner | Durable store | Writers | Readers |
|---|---|---|---|---|
| Administrator and permissions | Control plane authorization module | Control data | Control plane | Admin gateway |
| Device identity and trust | Control plane device module | Control data | Control plane | Runner and admin gateway |
| Runner configuration and policy | Control plane policy module | Control data | Control plane | Runner |
| Lease lifecycle | Control plane scheduler | Control data | Control plane | Runner and admin gateway |
| Provider budget and stop state | Control plane scheduler | Control data | Control plane | Runner and admin gateway |
| Provider request permits | Control plane scheduler | Control data | Control plane | Runner and admin gateway |
| Raw receipt lifecycle and outbox | Control plane ingestion module | Control data | Control plane | Crawler core and admin gateway |
| Normalized job catalog and ingest receipts | Crawler core through jobs store | Jobs data | Crawler core only | Public and admin APIs |
| Local user saves | Client application | Local device storage | That client | That client |
| Release state | Control plane release module | Control data | Control plane | Runner and admin gateway |
| Audit chain and checkpoints | Control plane audit module | Control data | Control plane | Permitted admin |

Redis accelerates coordination. It is never the only evidence that a campaign, lease, permit, provider state, audit event, or catalog write exists. Before a runner makes a provider request, it obtains one `RequestPermit` from the control plane. The scheduler durably inserts the permit in the provider budget window before returning it. Redis caches window capacity only. A restart rebuilds Redis keys from durable permits before dispatch resumes. Expired unused permits stay consumed for their window. This favors lower traffic over an accidental budget overrun.

## Device lifecycle

```text
pending -> active -> offline
pending|active|offline|disabled -> blocked
pending -> quarantined
active -> disabled
active -> quarantined
blocked -> blocked_from_state
offline -> active
offline -> quarantined
disabled -> active
disabled -> quarantined
quarantined -> active
pending|active|offline|disabled|blocked|quarantined -> retired
```

- `pending` means enrollment exists but the enrollment checks and first authenticated heartbeat in `DATA_MODEL.md` have not activated work. Its trust is `unevaluated`.
- `active` means the device passed admission and can poll for work when its local Settings permit it. Its trust is `trusted`.
- `offline` means the heartbeat deadline passed. The device record remains valid, but active leases expire for reassignment. A later authenticated heartbeat returns it to `active`.
- `disabled` means the local client reported `disabled=true` in its heartbeat. The control plane issues no lease. A later heartbeat with `disabled=false` returns it to `active` if no other block applies.
- `blocked` means an administrator applied `BLOCK`. The record preserves `blocked_from_state`; only an administrator applying `UNBLOCK` can restore that prior state. Unblocking a never-admitted device returns it to `pending`, not `active`.
- `quarantined` means policy, integrity, revocation, protocol-floor, or repeated invalid-report thresholds prevent work. Its trust is `untrusted`. Only a permitted administrator can restore it after review.
- `retired` means the device can never authenticate again. It remains readable for audit history.

`device_id` is a generated stable identifier. It identifies a device. It is not a credential. `trust` records the admission evaluation and is not a second lifecycle state.

## Lease lifecycle

```text
pending -> offered -> active -> reported -> terminal
offered -> cancelled
offered -> pending
active -> cancelled
active -> expired -> pending
reported -> terminal
cancelled -> pending
```

- `pending` has no runner assignment.
- `offered` reserves the lease while the runner accepts the poll response. `AcceptLease` changes `offered` to `active` in one conditional transaction only when the offer-token hash and device match, and the device and provider are eligible. Disabling, quarantining, blocking, or provider stopping cancels an offered lease before the runner can accept it. A runner that does not acknowledge before the offer deadline returns it to `pending`.
- `active` has one device assignment and one expiry time.
- `reported` stores the runner report before validation and parse complete.
- `cancelled` is a recoverable lease state, not a terminal outcome. Cancellation releases the device and offer ownership but retains completed intervals. The lease returns to `pending` when the device is unblocked, restored from quarantine, re-enabled, or the provider is resumed. An explicit campaign stop may instead terminalize the remaining work as `cancelled`.
- `terminal` records `accepted`, `rejected`, `failed`, or `cancelled` as the terminal outcome. A terminal lease never returns to any other state.
- `expired` means the runner did not finish before expiry. Completed intervals remain durable. Only the remaining work returns to `pending`.

The scheduler owns every transition. A runner can ask to cancel and can report, but cannot mark a lease terminal itself.

## Provider lifecycle

```text
ready -> cooling -> ready
ready -> stopped
cooling -> stopped
stopped -> ready
```

- `ready` permits leases subject to the global provider budget.
- `cooling` follows `PROVIDER_SIGNAL_RATE_LIMITED` evidence reaching `provider_cooldown_threshold` within the current observation window. New work waits until `cooldown_until`, then returns to `ready` automatically.
- `stopped` follows `UNAUTHORIZED`, `FORBIDDEN`, `NOT_ACCEPTABLE`, `PROXY_AUTH_REQUIRED`, `UNAVAILABLE_FOR_LEGAL_REASONS`, or `CHALLENGE`. Only an administrator with `campaigns.manage` can resume it.
- `NOT_FOUND` is a normal terminal observation. `SERVER_ERROR` and `TRANSPORT_FAILURE` are retryable and may rotate local route. `MALFORMED_RESPONSE` is a failed result and creates no company or job write.

Route-local rotation uses `LocalRouteState` on one runner. That state identifies a route only by a local hash and is never uploaded as an endpoint inventory. It can occur for ordinary transport failures or per-route rate limits inside one global provider budget. It never bypasses `cooling` or `stopped`. Direct fallback is allowed only after proxy transport failure exhausts the local pool. It also obeys `cooling`, `stopped`, and the global budget.

## Campaign lifecycle

```text
draft -> active -> paused -> active
draft -> cancelled
active -> stopping -> stopped
paused -> stopping -> stopped
stopped -> archived
cancelled -> archived
```

Only an administrator with `campaigns.manage` can create, activate, pause, resume, stop, cancel, or archive a campaign. A stop prevents new leases immediately. A cancellation requests active lease cancellation, retains completed intervals, and preserves audit history. `DeleteCampaign` is allowed only for a `draft` campaign with no leases; it removes that draft row and writes an audit event. It is not an alternative to cancellation for active work.

Each campaign has the fields defined in `DATA_MODEL.md`, including a finite candidate range for range campaigns, an explicit stop policy, and one global request budget. The scheduler sizes range leases from observed completion rate and the configured target duration. It does not use a fixed candidate count across all devices.

## Release lifecycle

```text
staged -> canary -> promoted
canary -> halted -> rolled_back
promoted -> superseded
```

CI creates a `staged` release after protected workflows build, attest, and sign it. A permitted administrator approves it and authorizes the first canary. The control plane automatically promotes a healthy canary after its configured observation period; `PromoteRelease` records an authorized manual promotion under the same health checks. A failed canary becomes `halted`, rolls affected devices back to the last healthy release as `rolled_back`, and writes an audit event. A permitted administrator must authorize another attempt. `PauseRelease` suspends new device admissions to the canary without changing its lifecycle state; resuming continues the same canary.

## Result and outbox ownership

1. The control plane validates a result report and writes `result_receipts` plus an outbox event in one control-data transaction.
2. The crawler-core ingestion worker claims the outbox event, parses the payload, and in one jobs-data transaction writes normalized companies/jobs, provenance, and `job_ingest_receipts`.
3. A repeated delivery first reads `job_ingest_receipts`; if present, it returns the stored parser outcome without rewriting the catalog.
4. After the jobs transaction commits, the worker marks the control outbox event consumed and sets `result_receipts.jobs_plane_committed_at`. These two control-data updates may lag the jobs commit and are safe to retry.
5. A receipt is fully committed only when its ingest receipt exists and `jobs_plane_committed_at` is set. Startup recovery replays every published but unconsumed outbox event and every receipt whose jobs commit marker is null.

Only crawler core writes normalized catalog rows. The control-plane API modules never write jobs data directly.

## Invariants

1. At most one active or offered lease owns a refresh task or an uncompleted range interval.
2. A terminal lease does not return to active.
3. A quarantined, disabled, blocked, retired, or protocol-blocked device receives no lease.
4. A provider in `cooling` or `stopped` receives no new request allocation.
5. A result report succeeds only when its lease is active or reported, belongs to the authenticated device, and has an unexpired lease credential.
6. The same report receipt produces the same terminal result when retried.
7. Only crawler core writes normalized catalog rows.
8. Only the control plane resolves secret references and issues credentials.
9. Every administrative mutation appends an audit event before its response succeeds.

## Recovery rules

At startup, the control plane takes these steps before issuing leases:

1. Rebuild Redis provider budgets, durable permits, and outstanding lease coordination from control data.
2. Mark offers past their offer deadline as pending.
3. Mark active leases past expiry as expired.
4. Retain every validated completed interval, then materialize only uncompleted range intervals as pending work.
5. Reconcile result receipts that reached `reported` but not a terminal parser outcome.
6. Replay outbox events and incomplete jobs-plane commit markers as described above.
7. Reconcile release state and quarantine devices below the supported protocol floor after the configured grace period.

Each step is idempotent. Repeating recovery converges on the same pending work and never drops accepted catalog data.
