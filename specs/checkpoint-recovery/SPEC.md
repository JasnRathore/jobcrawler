# Job Refresh Checkpoint Recovery and Rate-Limit Reporting

- **Status:** Implemented; local verification complete, remote Turso integration unverified
- **Scope:** Per-company job refresh recovery; brute-force checkpoint behavior is unchanged
- **Research:** [RESEARCH.md](RESEARCH.md)

## 1. Summary

Interrupted job refreshes are recoverable at company boundaries, rate-limit
stops include actionable retry information, and the shared request-rate policy
is preserved.

The design keeps destination limits fail-closed. A `429`, access-control
response, or recognized challenge stops the current update run; the crawler
does not automatically wait and resume, change egress, or continue through
another provider. Progress completed before the stop is retained, and a later
operator-started invocation can resume after the reported retry time.

Job refreshes checkpoint each company. This implementation is limited to
companies already discovered and stored in the database; it does not improve
or expand candidate enumeration.

Implementation details and verification status are recorded in section 13.

## 2. Baseline behavior before implementation

### 2.1 Job refresh

`--update --jobs` gathers companies across registered providers and updates
them concurrently. Every HTTP request uses the run's shared `--rps` limiter;
`--workers` limits concurrency but does not multiply the configured rate.
Ordinary transport and server failures have bounded retries, with each retry
passing through the same limiter.

The database already replaces one company's jobs and refreshes saved bookmark
snapshots in a transaction. The completion checkpoint is written afterward in
a separate operation. A crash between those operations can therefore cause a
company's jobs to be fetched and replaced again on the next run.

A destination restriction signal cancels the shared update context. A valid
`Retry-After` is parsed into the in-memory error, but the time is not persisted
with the recovery state. The update run does not wait or resume automatically.
Per-company checkpoint rows are cleared after a fully successful update.

The checkpoint table is keyed only by provider and company, so there is no
explicit durable run identity, target snapshot, aggregate progress record, or
protection against two update processes mixing progress in the same database.

### 2.2 Brute-force resume (unchanged)

Brute-force checkpoint cadence, candidate outcome tracking, retry behavior,
and failure-file handling are explicitly outside this proposal. They remain
unchanged. The research note records current implementation facts for
maintainers, not a plan to make brute-force enumeration more persistent or
efficient.

The code facts and their source references are captured in
[RESEARCH.md](RESEARCH.md).

## 3. Goals

- Commit refreshed job data and its company-completion marker atomically.
- Resume an interrupted multi-provider update against the same target set.
- Keep successful completion checkpoints until the full update run succeeds.
- Explain the stop provider, stop reason, completed work, remaining work, and
  valid `Retry-After` time to the operator.
- Do not issue more provider requests after a destination stop signal.
- Do not automatically wait through a destination stop and resume.
- Make failures to persist progress stop the run rather than silently
  continuing beyond the last durable checkpoint.
- Preserve a fresh full refresh for each new update run after a previous run
  completes successfully.
- Preserve existing brute-force checkpoint and retry behavior.

## 4. Non-goals

- Changing provider APIs, candidate generation, or the word-list workflow.
- Increasing `--rps`, adding per-proxy rate multiplication, rotating egress,
  or changing the manual proxy policy.
- Optimizing brute-force checkpoint cadence, retaining per-candidate brute
  failures for automatic retry, or otherwise making candidate enumeration
  more persistent.
- Automatically retrying a `429`, bypassing an access-control response, or
  switching to another provider after a stop.
- Guaranteeing exactly-once HTTP requests. A network failure during a remote
  database commit can leave the client unsure whether the transaction
  committed.
- Adding a background scheduler, service, or new external queue dependency.
- Making `failed.txt` the authoritative source of resume state.

## 5. Design decisions adopted for this draft

The following defaults apply unless a later review changes them:

1. A destination stop aborts the entire active `--update --jobs` run, not only
   the provider that returned the response.
2. The command exits on a destination stop. It persists a valid retry time and
   requires a later operator-started rerun; it never sleeps and resumes
   automatically.
3. Job-update completion markers are recovery state. A completed full run
   retires its recovery state, and a subsequent invocation refreshes all
   companies again.
4. Job data and its completion marker share one transaction. If a remote
   commit response is ambiguous, recovery consults the durable marker; it
   safely repeats an unconfirmed company update rather than claiming
   exactly-once behavior.
5. One update run owns a fixed target snapshot and only one update run may be
   active against a database at a time.
6. Brute-force cursor cadence, failure handling, and resume semantics are
   unchanged by this proposal.

## 6. Job-update recovery contract

### 6.1 Run creation and target snapshot

On a fresh `--update --jobs` invocation:

1. Read the company set for every registered provider.
2. Build a deterministic target order: providers in registered sorted order,
   then company slugs in database order.
3. Persist an update-run record and its target snapshot before dispatching
   provider requests.
4. Assign a unique run ID. Record the total target count and start time.

The snapshot defines what this run means. Companies added after the snapshot
are not added to an interrupted run; they are included in the next fresh
update run. A completed run is not resumed by a later invocation.

If an incomplete run exists, a later `--update --jobs` invocation resumes
that run's pending targets by default. It must not silently replace the
snapshot with a newly enumerated target set.

### 6.2 Run and target states

The persistent run state must distinguish at least:

- `running`: an owner currently holds the run.
- `paused`: the process stopped with recoverable work remaining.
- `completed`: every snapshotted target is terminal, either `completed` or
  `gone`.

Each target has a durable `pending`, `completed`, or `gone` state. A `gone`
target is one whose provider board answered `404`, so the run treats it as
terminal instead of retrying a dead slug. Optional diagnostic fields may
record attempt count and the last error category/message, but raw response
bodies and sensitive headers must never be stored.

Only one live update owner may write progress for a database. A second
invocation while the owner is active exits with a clear "update already in
progress" error. Ownership must be recoverable after a process crash using a
bounded lease/heartbeat or equivalent database-backed mechanism. A stale
owner must not block recovery indefinitely.

The initial lease proposal is a 10-second heartbeat and a 60-second lease,
using database time and an owner/fencing token. A process that cannot renew
ownership must cancel its run context and stop dispatching more requests. A
new owner may take over only after expiry and must increment the fencing
token; state writes from an older token are rejected. Already-sent provider
requests cannot be fenced or recalled, so the system does not promise that a
network-partitioned former owner has zero in-flight requests.

Target and run transitions:

| Event | Run state | Target state | Action |
|---|---|---|---|
| New run created | `running` | `pending` | Persist snapshot before dispatch |
| Target update commits | `running` | `completed` | Commit jobs, bookmarks, and target marker together |
| Company board returns `404` | `running` | `gone` | Retire the target and mark the company gone so later runs skip it |
| Provider retries exhausted | Continue unrelated targets | Keep failed target `pending` | Record sanitized error; report partial failure at run end |
| Database write/commit or lease error | `paused` | Keep uncommitted targets `pending` | Stop dispatch and cancel in-flight work where possible |
| Destination stop received | `paused` | Keep unfinished targets `pending` | Stop dispatch, cancel in-flight work, persist stop details |
| Graceful interruption | `paused` | Keep unfinished targets `pending` | Stop dispatch and release ownership |
| All targets terminal | `completed` | All `completed` or `gone` | Retire resumable target state |

### 6.3 Atomic company completion

Replace the separate job write and checkpoint write with one database
operation. In a single transaction it must:

1. Replace the company's indexed jobs.
2. Refresh saved bookmark snapshots and availability as today.
3. Mark this `(run_id, provider, company_slug)` target completed.

Commit is the boundary for completion. If any statement fails, roll back and
leave the target pending. Do not write a success checkpoint before the job
replacement commits.

If `Commit` returns an error, report the outcome as uncertain; do not assume
that it necessarily rolled back. Stop or pause the run. On recovery, inspect
the target marker: if it is completed, skip the target; otherwise fetch and
replace its jobs again. The replacement operation is idempotent by provider,
company, and job ID, so a safe re-fetch is preferred to falsely marking work
complete.

The local SQLite and configured remote Turso/libSQL paths must both pass
transaction integration tests. If the remote driver cannot uphold the
required transaction contract, the feature must fail visibly for that mode;
it must not fall back to separate non-atomic writes while claiming atomicity.

### 6.4 Rate-limit and access-control stop

When a provider response is classified as a destination stop:

- Stop dispatching queued targets and cancel in-flight requests where the
  request context permits. Already-sent requests cannot be recalled.
- Stop the entire active update run, including targets for other providers.
- Persist the run as `paused`, with stop provider, HTTP status/category,
  timestamp, and a parsed `Retry-After` deadline when valid.
- Do not mark pending, canceled, or uncertain targets completed.
- Do not retry the stopped request or automatically wait and resume.
- Return a non-zero command result with a concise recovery message.

The stop classification includes HTTP 429 and the current access-control or
challenge signals: 401, 403, 407, 406, 451, and recognized challenge headers.
The exact set remains centralized with provider response classification.

A `404` from a company board is not a stop. It is a definitive not-found
result. The target is retired as `gone`, the company is marked gone, and the
run continues. Only a later discovery that re-adds the company clears the
marker.

`Retry-After` accepts the HTTP-date and delay-seconds forms defined by RFC
9110. If a valid future deadline was received, a rerun before that time sends
no provider requests and tells the operator when retry may begin. A missing,
invalid, or already-past value is reported as unavailable; the program does
not invent a provider-specific delay. The operator remains responsible for
following the provider's published access policy.

`--cooldown` does not override this stop policy. It must not be presented as
an automatic wait after a destination restriction.

### 6.5 Rerun and completion

On resumption:

1. Acquire ownership of the paused run.
2. If its persisted retry deadline is still in the future, exit before any
   target request.
3. Load the original target snapshot.
4. Skip targets that are already `completed` or `gone`.
5. Process the remaining targets using the existing shared `--rps` limiter
   and `--workers` concurrency limit.

When every target is terminal, mark the run completed and retire its
resumable target/checkpoint state. The next invocation creates a new full
refresh. Cleanup must not occur until the complete run state is durably
committed.

If ordinary provider errors remain after bounded retries, allow unrelated
queued companies to finish as today. Leave failed targets pending, mark the
run paused after workers drain, return a non-zero result, and resume those
targets on the next invocation. A destination stop cancels dispatch for the
entire run immediately. A database write/commit or lease error is fail-stop:
stop dispatch, cancel in-flight work where possible, and leave uncommitted
targets pending.

### 6.6 Progress and operator output

At start, report whether the command is starting a fresh run or resuming one,
its run ID, and completed/total/pending counts. During execution, report
aggregate counts without producing one line per retry. On exit, report:

- completed, gone, pending, and failed/uncertain target counts;
- the provider and status that stopped the run, if applicable;
- the parsed earliest retry time, if available;
- whether the run is resumable and the command to invoke again.

Counts must derive from persisted run/target state, not just worker-local
counters. Do not log response bodies, authorization values, cookies, or
unfiltered response headers.

## 7. Persistence and migration

Version 1 of the database migration adds `job_update_runs` and
`job_update_targets`, plus the `schema_migrations` registry. The migration is
transactional and idempotent and preserves the existing checkpoint table for
compatibility with the first-run import.

Migration requirements:

- Preserve existing job rows, bookmarks, and brute-force cursor positions.
- Treat legacy provider/company job checkpoints as completed targets for a
  recovered run built from the current company set; legacy rows do not contain
  enough information to reconstruct the former full target snapshot.
- Leave existing brute-force cursor and `failed.txt` behavior unchanged.
- Make migrations safe for both local and remote database modes and test
  startup against databases containing the old schema.
- Keep only resumable state active after completion. Any retained summary
  history must be bounded and must not affect which targets a fresh run
  processes.

## 8. Compatibility and unchanged behavior

- The CLI consistency change replaced the `--update --jobs` pair with the
  `crawler update` command. The run still snapshots companies and keeps the
  same recovery behavior.
- Keep the shared `--rps` aggregate limit across providers, workers, direct
  requests, and manually proxied requests. Every retry consumes a limiter
  token.
- Keep `--workers` as a concurrency bound, not a rate-limit setting.
- Preserve existing bounded transport/5xx retry behavior, except that no
  destination stop response is retried.
- Do not change word-list normalization, provider selection, or brute-force
  candidate ordering, checkpoint cadence, or failure handling.
- Do not let proxy count, checkpoint frequency, or retries increase request
  volume beyond the configured shared limiter.

## 9. Acceptance criteria

### Job update

1. A successful company update and its completion marker are visible together
   or not at all after a transaction failure.
2. A crash after commit but before progress logging does not cause a completed
   target to be fetched again on resume.
3. A crash or failure before commit leaves the target pending.
4. A 429 with valid `Retry-After` stops the entire update, persists the
   deadline, and sends no new requests before that deadline on rerun.
5. A stop without a valid `Retry-After` is reported without an invented
   deadline and is never automatically retried.
6. A rerun skips `completed` and `gone` targets and processes the remainder
   from the original snapshot. A run whose targets are all terminal retires
   resume state; a later invocation refreshes all targets.
7. Concurrent update invocations against the same database cannot mix or
   corrupt run state.
8. Progress output matches persisted target states and does not expose
   response bodies or secrets.
9. Local and remote database modes validate transaction behavior, including
   simulated/observed ambiguous commit errors and reconciliation on restart.

10. Existing brute-force cadence, failure handling, and `--resume` behavior
    are not changed by this work.

## 10. Test plan

- Use a transaction-capable fake or test database to inject failures during
  job replacement and target completion.
- Verify atomic job rows, bookmark snapshots, and completion markers.
- Use deterministic fake providers and HTTP transports to test per-company
  success, generic errors, 429 with/without each `Retry-After` form, access
  control, challenge headers, cancellation, and in-flight work.
- Test run snapshot stability, resume skipping, fresh-run behavior after
  success, single-active-run protection, stale-owner recovery, and progress
  counts.
- Test local and remote transaction integration separately; an in-memory
  SQLite test alone does not establish remote-driver behavior.
- Test that each retry consumes the same global rate limiter and that no
  retry or worker begins after a persisted stop.
- Test migrations from the current schema, including an old job-update
  checkpoint table. Run existing brute-force tests as regression coverage.
- Run focused database, update, provider-stop, and brute-force tests, followed
  by `go test ./...` and `go vet ./...`.

## 11. Risks and mitigations

- **Remote transaction certainty:** the pinned remote driver exposes
  transactions, but a lost commit response may be ambiguous. Reconciliation
  must inspect durable completion state on the next run; do not promise
  exactly-once requests. See [RESEARCH.md](RESEARCH.md).
- **Driver lifecycle:** the research note reports that the currently pinned
  `libsql-client-go` repository is deprecated. Driver replacement is outside
  this feature unless transaction tests fail or maintenance work is approved.
- **Lease policy:** use a database-backed owner token and heartbeat; the
  implementation must ensure a stale owner stops before dispatching another
  request and test recovery after process termination.
- **Brute-force scope:** cadence and failure improvements are deliberately
  deferred. Do not couple them to job-update recovery or alter their behavior
  in this change.

## 12. Research references

See [RESEARCH.md](RESEARCH.md) for source-backed details and uncertainty. Key
primary sources:

- [SQLite transaction control](https://www.sqlite.org/lang_transaction.html)
- [SQLite atomic commit](https://www.sqlite.org/atomiccommit.html)
- [Go database transactions](https://go.dev/doc/database/execute-transactions)
- [RFC 6585, section 4: 429 Too Many Requests](https://www.rfc-editor.org/rfc/rfc6585.html#section-4)
- [RFC 9110, section 10.2.3: Retry-After](https://www.rfc-editor.org/rfc/rfc9110.html#section-10.2.3)

## 13. Implementation status

The implementation adds fixed run snapshots, durable target progress,
database-time owner leases with fencing, atomic job/bookmark/target commits,
legacy-checkpoint import, and persisted `Retry-After` deadlines. Update
orchestration stops dispatch on destination limits or persistence/lease
failures, then reports durable completed, gone, pending, and failed counts. A `404`
from a company board retires that target as `gone` and records the company, so
one dead slug no longer pauses the run. Existing brute-force checkpoint
behavior is unchanged.

Verified locally with `go test ./...`, focused database recovery tests, and
`go vet ./...`. The `db` module tests run in `db/`. A live remote Turso
transaction integration test was not run; remote commit behavior and
ambiguous-commit reconciliation remain an environment-level verification item.
The `gone_at` migration uses the same in-transaction DDL path as the existing
schema migrations, so it adds no new remote-driver requirement.
