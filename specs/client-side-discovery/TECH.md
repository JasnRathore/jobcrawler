# Client-side discovery and job refresh: technical plan

## Context

This plan is pinned to two repositories:

- Crawler: [`JasnRathore/jobcrawler@f536384`](https://github.com/JasnRathore/jobcrawler/commit/f536384f8bb96083c4a6d3b121e2948e24aa946a)
- Web app: [`JasnRathore/jobcrawler-web@cef5afa`](https://github.com/JasnRathore/jobcrawler-web/commit/cef5afa880e4086010853ffc79216eadd341c5ca)

The Go crawler owns discovery, job fetching, schema, and all writes. Providers are registered through a narrow interface ([`providers.go` (313-319)](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/providers.go#L313-L319)); each adapter exposes a company check and a job fetch ([Greenhouse](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/provider_greenhouse.go#L22-L114), [Lever](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/provider_lever.go#L28-L58), [Ashby](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/provider_ashbyhq.go#L23-L58), [Workable](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/provider_workable.go#L23-L57)). Word-list variants are generated in [`main.go` (693-704)](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/main.go#L693-L704) and brute positions in [`bruteforce.go` (367-384)](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/bruteforce.go#L367-L384). Job refresh is driven by [`jobs.go` (68)](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/jobs.go#L68) and writes through [`db.ReplaceProviderJobs`](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/db/db.go#L1516). The schema is created idempotently in [`db/db.go` (64-130)](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/db/db.go#L64-L130) and mirrored in `schema.sql`.

The web app is read-only today. It connects to Turso from server code ([`lib/turso.ts`](https://github.com/JasnRathore/jobcrawler-web/blob/cef5afa880e4086010853ffc79216eadd341c5ca/lib/turso.ts)) and serves searches through [`app/api/jobs/route.ts`](https://github.com/JasnRathore/jobcrawler-web/blob/cef5afa880e4086010853ffc79216eadd341c5ca/app/api/jobs/route.ts), which already rejects cross-origin browser requests with [`isSameOriginRequest`](https://github.com/JasnRathore/jobcrawler-web/blob/cef5afa880e4086010853ffc79216eadd341c5ca/lib/same-origin-request.ts). The browser UI lives in [`components/job-browser.tsx`](https://github.com/JasnRathore/jobcrawler-web/blob/cef5afa880e4086010853ffc79216eadd341c5ca/components/job-browser.tsx).

The enabling fact is that all four public board APIs send `Access-Control-Allow-Origin: *`, verified on 2026-11-28:

| Provider | Check / job endpoint |
|---|---|
| Greenhouse | `HEAD https://boards-api.greenhouse.io/v1/boards/{slug}`; jobs `GET .../jobs?content=true` |
| Lever | `GET https://api.lever.co/v0/postings/{slug}?mode=json` |
| Lever EU | `GET https://api.eu.lever.co/v0/postings/{slug}?mode=json` |
| Ashby | `GET https://api.ashbyhq.com/posting-api/job-board/{slug}` |
| Workable | `GET https://apply.workable.com/api/v1/widget/accounts/{slug}` |

A browser fetch with `Accept: application/json` is CORS-safelisted, so no preflight is needed. The browser cannot set `User-Agent`; that is the one request property the client cannot mirror. If a provider starts rejecting browser-shaped requests, client work for that provider must fail closed.

There is no existing queue, client identity, or write path in the web app. This plan adds them without changing the Go CLI's default behavior.

## Proposed changes

### Trust boundary and contract

The browser is untrusted. It may claim only leased work, may report only the tasks it was leased, and may never write the database directly. Two write paths exist:

1. **Discovery**: server re-verifies a positive before inserting into `provider_companies`.
2. **Jobs**: server validates and stages the raw provider response; the Go crawler normalizes and writes `indexed_jobs`.

Keeping normalization in Go avoids duplicating five parsers in TypeScript and keeps one source of truth for job shape. The cost is that on-demand job indexing waits for the next ingest; the product spec makes that explicit.

### Schema

Add these tables to the `schema` constant in `db/db.go` and mirror them in `schema.sql`. `CREATE TABLE IF NOT EXISTS` runs on every startup, so existing local and remote databases are upgraded without a versioned migration.

```sql
CREATE TABLE IF NOT EXISTS discovery_tasks (
    provider TEXT NOT NULL,
    slug TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending', -- pending|leased|found|not_found|failed
    source TEXT NOT NULL DEFAULT 'word',    -- word|brute|ondemand
    attempts INTEGER NOT NULL DEFAULT 0,
    lease_owner TEXT NOT NULL DEFAULT '',
    lease_expires_at INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (provider, slug)
);
CREATE INDEX IF NOT EXISTS discovery_tasks_claim_idx
    ON discovery_tasks(provider, status, slug);

CREATE TABLE IF NOT EXISTS discovery_ranges (
    provider TEXT NOT NULL,
    min_length INTEGER NOT NULL,
    max_length INTEGER NOT NULL,
    alphabet TEXT NOT NULL,
    next_index INTEGER NOT NULL DEFAULT 0,
    total INTEGER NOT NULL,
    enabled INTEGER NOT NULL DEFAULT 1,
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (provider, min_length, max_length, alphabet)
);

CREATE TABLE IF NOT EXISTS job_refresh_tasks (
    provider TEXT NOT NULL,
    company_slug TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending', -- pending|leased|staged|done
    priority INTEGER NOT NULL DEFAULT 0,
    attempts INTEGER NOT NULL DEFAULT 0,
    lease_owner TEXT NOT NULL DEFAULT '',
    lease_expires_at INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    requested_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (provider, company_slug)
);
CREATE INDEX IF NOT EXISTS job_refresh_tasks_claim_idx
    ON job_refresh_tasks(status, priority DESC, requested_at);

CREATE TABLE IF NOT EXISTS client_job_payloads (
    provider TEXT NOT NULL,
    company_slug TEXT NOT NULL,
    payload TEXT NOT NULL,
    fetched_at TEXT NOT NULL,
    received_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    client_id TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'staged', -- staged|ingested|rejected
    reason TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (provider, company_slug)
);

CREATE TABLE IF NOT EXISTS provider_health (
    provider TEXT PRIMARY KEY,
    enabled INTEGER NOT NULL DEFAULT 1,
    paused_until INTEGER NOT NULL DEFAULT 0,
    reason TEXT NOT NULL DEFAULT '',
    last_status INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS client_work_clients (
    client_id TEXT PRIMARY KEY,
    address_hash TEXT NOT NULL DEFAULT '',
    trust INTEGER NOT NULL DEFAULT 0,
    claims_window_start INTEGER NOT NULL DEFAULT 0,
    claims_in_window INTEGER NOT NULL DEFAULT 0,
    tasks_window_start INTEGER NOT NULL DEFAULT 0,
    tasks_in_window INTEGER NOT NULL DEFAULT 0,
    tasks_day_start INTEGER NOT NULL DEFAULT 0,
    tasks_today INTEGER NOT NULL DEFAULT 0,
    blocked_until INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS client_work_clients_address_idx
    ON client_work_clients(address_hash);

CREATE TABLE IF NOT EXISTS client_work_settings (
    key TEXT PRIMARY KEY, -- enabled|paused_until|batch_discovery|batch_jobs
    value TEXT NOT NULL,
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);
```

`client_job_payloads` holds one row per company. A newer accepted payload replaces an older one only when its `fetched_at` is newer; stale payloads are rejected at insert time.

### Go crawler changes

**Seeding.** Add a `queue` subcommand so the root discovery command stays unchanged:

```text
crawler queue seed --provider greenhouse --words companies.txt
crawler queue seed --provider greenhouse --brute --min 4 --max 5
crawler queue seed --due --older-than 6h
crawler queue ingest
crawler queue status
crawler queue enable --provider greenhouse
crawler queue disable --provider greenhouse
crawler queue pause --provider greenhouse --for 15m
crawler queue pause --all --for 1h
crawler queue resume --all
crawler queue purge --provider greenhouse --status pending
```

- `seed --words` reuses `variants()` and inserts `discovery_tasks` with `ON CONFLICT DO NOTHING`, in batches of 1,000.
- `seed --brute` inserts only a `discovery_ranges` row with `next_index = 0` and the existing `bruteCount` total. The claim endpoint materializes the next 1,000 slugs from the cursor, so a 26^5 range never becomes millions of rows.
- `ingest` drains `client_job_payloads` where `status = 'staged'`.

**Parser extraction.** `fetchGreenhouseJobs` decodes and validates the response inline. Extract the post-fetch portion into `parseGreenhouseJobs(slug string, body []byte) ([]db.Job, error)` so ingest and the normal fetch path share it. The other providers already expose `parseLeverJobs`, `parseAshbyHQJobs`, and `parseWorkableJobs`.

**Ingest.** Add `client_ingest.go` with a provider switch that calls the matching parser. For each staged payload:

1. Validate `provider` is registered and `slug` matches the row.
2. Parse the body; reject malformed or provider-incomplete responses.
3. Call `ReplaceProviderJobs(ctx, provider, slug, jobs)` in the same transaction that marks the payload `ingested` and the job task `done`.
4. On parse failure, mark the payload `rejected` with a reason and leave the job task `pending` with a bounded attempt count.

`crawler queue ingest` processes a bounded batch (100 payloads) and reports accepted, rejected, and remaining counts. Add `--ingest-client-jobs` to `--update --jobs` so the existing refresh command can drain staged payloads first; it is off by default to preserve current behavior.

**Discovery task creation.** When `ingest` or a verified on-demand report records a new company, insert a `job_refresh_tasks` row with `priority = 1`. A periodic seed (`queue seed --due`) inserts pending rows for companies whose last refresh is older than six hours.

### Web app: coordinator

Add a server-only module `lib/client-work/`:

- `config.ts` — reads `CLIENT_WORK_SECRET`, caps, lease seconds, and provider enablement. If the secret is missing, every client-work route returns 503 and the UI disables the toggle.
- `tokens.ts` — HMAC-SHA256 token `v1.<clientId>.<issuedAt>.<signature>`; verifies signature, age (24 h), and client binding.
- `store.ts` — a `ClientWorkStore` interface over the Turso connection so route handlers and tests share one seam.
- `queue.ts` — atomic claim, lease reclaim, range materialization, and report application.
- `providers.ts` — endpoint templates, status mapping, response size caps, and slug validation (`^[a-z0-9][a-z0-9-]{0,62}$`).
- `verify.ts` — server-side re-check for positive discovery only.

Routes, all `no-store`, all gated by `isSameOriginRequest`:

```text
POST /api/client-work/claim    { kinds, max }           -> { token, tasks, leases, paused }
POST /api/client-work/report   { token, results }       -> { accepted, rejected, paused }
POST /api/client-work/on-demand{ company }              -> { requestToken, pairs, paused }
GET  /api/client-work/status                            -> { depth, paused, caps }
```

The first claim mints a random client id and sets it in an `httpOnly`, `SameSite=Lax` cookie; later calls use the cookie and ignore any client id in the body. The returned token is bound to that cookie value, so a copied token cannot be replayed from another browser profile.

**Claim.** Use one atomic `batch(..., "immediate")` so lease reclaim and task leasing cannot interleave with another client:

```sql
UPDATE discovery_tasks
SET status = 'pending', lease_owner = '', lease_expires_at = 0
WHERE status = 'leased' AND lease_expires_at < :now;

UPDATE discovery_tasks
SET status = 'leased', lease_owner = :client, lease_expires_at = :leaseUntil,
    attempts = attempts + 1
WHERE rowid IN (
  SELECT rowid FROM discovery_tasks
  WHERE provider = :provider AND status = 'pending'
  ORDER BY rowid LIMIT :limit
)
RETURNING provider, slug;
```

Run the second statement once per enabled provider inside the same batch. If pending discovery work for a provider is below a low-water mark and an enabled `discovery_ranges` row exists, materialize the next 1,000 slugs in the same transaction before claiming. Claim job tasks with the analogous `job_refresh_tasks` statement, filtered to `status IN ('pending','leased')` with an expired lease and `requested_at` older than the refresh cadence.

The claim route first checks `client_work_settings` for the global `enabled` and `paused_until` values; when either blocks work it returns an empty batch with a pause reason. The default batch is 5 discovery tasks and 2 job refreshes. `client_work_clients` is updated in the same transaction: reject if `blocked_until > now`, or if the client exceeded the claim window (6 per minute) or the daily task cap (1,000). The 300-per-session cap is enforced in the browser and is advisory to the server. A provider is claimable only when its `provider_health` row is missing or has `enabled = 1` and `paused_until <= now`.

**Report.** Validate the token, then for each result:

- `discovery/found` — re-check the provider endpoint server-side (5 s timeout, one attempt, direct egress, no proxy). On success, `INSERT INTO provider_companies ... ON CONFLICT DO NOTHING`, mark the task `found`, enqueue a priority-1 job task. On failure, mark `failed` and decrement client trust.
- `discovery/not_found` — mark `not_found`. Re-check a 2% sample; a mismatch decrements trust.
- `discovery/failed` — return to `pending` with `attempts + 1`; after three attempts mark `failed`. Never convert a failure into `not_found`.
- `discovery/blocked` — set `provider_health.paused_until` from `Retry-After` (cap 15 min, default 10 min), leave the task `pending`, and return the pause to the client.
- `job` — require a matching leased job task or on-demand token, `payload` ≤ 16 MiB, `fetchedAt` within 15 minutes, valid JSON, and the provider's top-level shape. Upsert into `client_job_payloads` only when `excluded.fetched_at > client_job_payloads.fetched_at`; mark the task `staged`.

The server never fetches a client-supplied URL. Verification builds the URL from the provider template and the validated slug.

**On-demand.** `POST /api/client-work/on-demand` returns the variant list and a short-lived HMAC `requestToken` containing the allowed `(provider, slug)` pairs. The browser checks those pairs directly, then submits them through `/report`. The server accepts an on-demand report only when the pair is in a token issued in the last 10 minutes. The route enforces 15 pairs per token and 60 pairs per client per hour, and excludes paused providers. This avoids a database row per search while still preventing arbitrary pairs.

When an on-demand check returns a body that already contains jobs (Lever, Lever EU, Ashby, Workable), the client may include that body in the same report. The server stages it exactly like a background job payload, and the next ingest indexes it. Otherwise the server enqueues a priority-1 `job_refresh_tasks` row for the verified company.

### Web app: client worker and UI

Add `lib/client-work/` for the browser:

- `providers.ts` — mirrors the server endpoint contract and maps statuses: `200/204` found, `404` not found, `429` rate limited, `401/403/406/407/451` blocked, `5xx`/network failed. Keep it in sync with the Go `CompanyEndpoints`; a fixture test asserts the exact URL templates.
- `scheduler.ts` — a small state machine: `idle → claiming → running → reporting → idle`, plus `paused(reason)` and `stopped`. One request at a time, `1500 ms + random(0..1000)` between requests, `AbortController` per request, 15 s timeout.
- `leader.ts` — `navigator.locks.request("client-work-leader", { mode: "exclusive" }, …)`; fall back to a `localStorage` heartbeat when Web Locks is unavailable. Only the leader claims work.
- `caps.ts` — local session/day counters keyed by local date; server caps are authoritative.
- `consent.ts` — `localStorage` flag for the opt-in; absent means off.
- `worker.ts` — a module worker that owns the loop and posts status back to the UI. If workers are unavailable, the loop runs on the main thread with `requestIdleCallback`.

Pause conditions: `document.visibilityState === "hidden"` for more than 30 s; `navigator.onLine === false`; `navigator.connection.saveData` or `effectiveType` in `slow-2g`/`2g`; battery below 20% and not charging (when the Battery API exists).

Mount a `ClientWorkProvider` and `ClientWorkToggle` in `app/layout.tsx`. The status card reads `GET /api/client-work/status` and shows queue depth, provider pauses, and the visitor's counters. It polls only while the toggle is on and the tab is visible.

Add an on-demand action to `job-browser.tsx`: when a search completes with no matching company, show a button that calls `/api/client-work/on-demand`, runs the pair checks, reports the results, and refreshes the search. Reuse the existing toast component for "Found", "No board found", and "Could not check right now". Remember the normalized company for a short cooldown to avoid repeat checks.

### End-to-end flow

```mermaid
sequenceDiagram
  participant B as Browser worker
  participant W as Next.js routes
  participant T as Turso
  participant G as Go crawler

  B->>W: claim(discovery, jobs)
  W->>T: atomic reclaim + lease
  T-->>W: tasks
  W-->>B: tasks + leases + pauses
  B->>B: fetch provider directly (CORS)
  B->>W: report(found, payload)
  W->>W: verify positive / validate payload
  W->>T: provider_companies, client_job_payloads
  G->>T: queue ingest
  G->>T: indexed_jobs
```

### Security and rate policy

- `CLIENT_WORK_SECRET` is server-only; tokens are HMAC-signed and bound to an `httpOnly`, `SameSite=Lax` client cookie. Tokens are never put in URLs or logs.
- `address_hash` is `HMAC-SHA256(secret, address)` truncated; raw addresses are not stored in client-work rows.
- Slugs are validated before URL construction. Provider names are allowlisted. The server never accepts a URL from the client.
- Report bodies are size-capped before JSON parsing (16 MiB payload, 64 KiB metadata).
- `isSameOriginRequest` remains the browser boundary; the HMAC token and rate limits handle direct HTTP clients.
- Client scheduling is the primary politeness control. The server adds claim-rate limits and refuses to lease paused providers. Server verification uses a small separate budget (positives only, one attempt) and never the proxy pool.
- A provider `429` or access-control signal pauses that provider for all client work. The server stores the pause; clients cannot clear it.
- Status and report responses contain only the requesting client's counters and the public queue/pause state. No token, address hash, or activity of another client is returned.

## Testing and validation

Map tests to the numbered `PRODUCT.md` invariants:

- **Schema and migration (PRODUCT 55, 60):** open an existing database fixture, run `newWithConnection`, and assert the new tables and indexes exist without altering existing rows. Re-run to prove idempotency.
- **Seeding and ranges (PRODUCT 40, 43):** word-list variants match `variants()`; duplicates collapse; a brute range stores a cursor and materializes bounded chunks; the cursor never skips or repeats a slug.
- **Claim atomicity (PRODUCT 12, 15, 20, 48):** concurrent claim calls against a test database return disjoint tasks; expired leases return to pending; two clients reporting the same task produce one row set.
- **Verification and trust (PRODUCT 16, 29-34):** a forged `found` is rejected; a real `found` inserts once; a mismatched task is rejected; negative sampling flags a lying client; rate limits and blocks apply per token and address hash.
- **Provider policy (PRODUCT 8, 23-28):** `429` sets the pause and returns the task to pending; `403/406/401/407/451` and challenge headers stop the provider; `404` is not found; `2xx` with a bad body is failed; no retry bypasses a pause.
- **Job staging and ingest (PRODUCT 15, 16, 35-39, 44):** stale payloads are rejected; newer payloads replace older; malformed payloads are rejected; ingest is idempotent; a payload for a removed company creates no rows; parse failure leaves the task retryable.
- **Client scheduler (PRODUCT 17-21, 23, 46-54):** state-machine tests for caps, hidden tab, offline, metered, low battery, leader election, abort, and backoff; a fake clock proves spacing and jitter.
- **On-demand (PRODUCT 5-11, 53):** variant generation, the 15-request and 60/hour caps, cooldown reuse, paused-provider skip, idempotent promotion, and the "could not check" versus "not found" distinction.
- **Contract drift (PRODUCT 51):** a fixture test asserts the browser endpoint templates and status mapping match the Go `CompanyEndpoints`; an integration test against a fake ATS server covers CORS-shaped responses. Generate `testdata/variants.json` and `testdata/brute-slugs.json` from the Go implementations and assert the TypeScript `variants()` and `bruteSlugAt()` produce identical output.
- **Browser manual checks:** enable/disable the toggle, close the tab, go offline, simulate `429` with a mock service worker, and confirm the status card and provider pause behavior.
- **End-to-end:** seed 100 slugs, run three simulated clients (a Node script using the same `providers.ts`), verify companies, staged payloads, ingest counts, and idempotent re-ingest.

Run `go test ./...` and `go vet ./...` in the crawler; run `npm run lint`, `npm run build`, and `npm test` in the web app.

## Parallelization

The work splits cleanly across the two repositories once the schema and endpoint contract above are agreed. Do not start both tracks before the contract is fixed.

```mermaid
flowchart LR
  contract[Agree schema + endpoint contract] --> go[Go: schema, queue, ingest]
  contract --> web[Web: routes, worker, UI]
  go --> integrate[Integration + end-to-end]
  web --> integrate
```

- **Go track:** worktree `../jobcrawler-client-work`, branch `feat/client-work-queue`; owns `db/db.go`, `schema.sql`, `client_ingest.go`, `queue.go`, parser extraction, and Go tests. Does not touch the web app.
- **Web track:** worktree `../jobcrawler-web-client-work`, branch `feat/client-work`; owns `lib/client-work/`, `app/api/client-work/`, `components/client-work/`, and the job-browser on-demand action. Does not touch the crawler.
- **Integration:** after both branches land, run the end-to-end script and the full suites. The schema contract is the merge point; the endpoint contract is verified by the fixture test.

## Risks and mitigations

- **Provider terms and visitor IP reputation:** opt-in only, bounded spacing, stop on any restriction, and never use client addresses to bypass a block. Document the trade-off in the consent copy.
- **Untrusted payloads:** stage raw bodies, validate size/shape/freshness, normalize in Go, and write atomically per company.
- **Turso write contention:** claim and report are short atomic batches; counters update in the same transaction; no long-held leases. Retry a claim once on a transient conflict.
- **Next.js serverless limits:** routes do no long work; verification is one bounded request for positives only. Set `maxDuration` if the platform requires it.
- **CORS or response-shape drift:** feature-detect per provider, fail closed, and pause the provider on restriction signals. The fixture test catches endpoint drift, not CORS policy changes.
- **Duplicate work:** short leases, expired-lease reclaim, idempotent upserts, and one accepted payload per company.
- **Brute-force scale:** ranges are cursors, not materialized rows; client caps bound the per-visitor contribution.
- **Endpoint contract drift between Go and TypeScript:** one fixture test and a documented sync point; a future shared JSON contract is a follow-up.
- **Privacy:** store only token ids, truncated address hashes, counters, and timestamps; do not log payloads or addresses.

## Follow-ups

- Port the provider normalizers to TypeScript or a Go WASM module so on-demand job indexing is immediate instead of waiting for ingest.
- Add a trust score that adjusts sampling, caps, and provider access per client.
- Add per-provider client budgets and an operator UI for queue depth, pauses, and purge.
- Add a scheduled operator ingest (Task Scheduler or cron) so staged payloads never wait on a manual run.
