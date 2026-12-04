# Current implementation: discovery and proxy routing

This is an as-is map of the code at `f536384f8bb96083c4a6d3b121e2948e24aa946a` (the repository `HEAD` when this was written). It records observed implementation behavior, not desired behavior. The links below are pinned to that commit. Read this alongside the source when changing it. The code is authoritative.

## Fast map

- The executable is a single Go `main` package using **Cobra** (`github.com/spf13/cobra v1.10.2`). `main.go:run` calls `newRootCommand().Execute()` with typed flags bound to a `cliOptions` struct. Provider flags are registered from `registeredProviders`. Greenhouse is selected if no provider flag is supplied, but `--words` requires an explicit provider flag. At most one provider may be selected. Registered providers are Greenhouse, Lever, Lever EU, Workable, and Ashby.
- Word-list and brute-force discovery share a `checkPool`, one configured provider, the same request limiter, and the optional `proxyPool`. When both discovery flags are given, word-list candidates are fully drained before brute-force candidates are generated. One `seen` set deduplicates them.
- `--proxies` loads one local JSON file or one HTTP or HTTPS URL at startup. It does **not** probe entries against the selected provider at startup because the probe code was removed. It creates a route for every eligible entry and rotates requests through exclusive per-peer LRU leases. `--proxies off` is the default and selects direct egress.
- `--collect-proxies` is **disabled** and returns an explicit error because it probed candidates against job-board endpoints.
- `proxy refresh` and `proxy filter` are **implemented** as Cobra subcommands in `proxy_refresh.go` and `proxy_filter.go`. The subcommands gather and normalize public proxy lists and live-check them against a neutral endpoint. They do **not** probe job boards.
- There is no automatic source refresh, time-bounded proxy cache, background gatherer, or automatic mode flag (`--proxy-mode auto`) in this revision.

## Entry points and invocation behavior

[`main.go`](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/main.go#L63-L92) implements `run` using Cobra. Provider flags are registered from `registeredProviders`. Greenhouse is selected if no provider flag is supplied, but `--words` requires an explicit provider flag. At most one provider may be selected. Registered providers are Greenhouse, Lever, Lever EU, Workable, and Ashby.

The following table lists current defaults and validation:

| Invocation control | Current behavior in code |
| --- | --- |
| `--proxies` | Defaults to `off`. Otherwise accepts one path or one `http` or `https` URL. The pool is loaded without startup probes. |
| `--proxy-save` | Saves surviving runtime pool peers. Warns that it has no effect without `--proxies` or with `--dashboard`. |
| `--proxy-reuse-min` | Defaults to zero. Warns that it has no effect without `--proxies`. |
| `--proxy-failures` | Defaults to five consecutive failed outcomes. Rate-limited outcomes increment the counter but do not trigger eviction on that release. Values below one are rejected. |
| `--proxy-probe-timeout` | **Deprecated**. The flag is kept for compatibility but the probe code is removed. Nonpositive values are rejected. |
| `--cooldown` | **Deprecated but functional**. Caps per-route `Retry-After` cooling and the cross-route provider pause. Negative values are rejected. |
| `--allow-direct-fallback` | **Disabled**. Marked deprecated, and validation rejects it with an error. |
| `--collect-proxies FILE` | **Disabled**. Returns the error "legacy --collect-proxies mode is disabled because it probes candidates against job-board endpoints". |
| `--proxy-sources` | **Deprecated**. The flag is kept with the note "legacy collection input; collection mode is disabled". |
| `--collect-iterations` | **Deprecated**. Kept for compatibility. |

`--words` and `--brute` both default off. If neither is selected and no other work mode is selected, the normal discovery path submits no company candidates. Brute-only mode defaults to slug lengths 4 through 5. `--workers` defaults to 64 and `--rps` to 50. The CLI's no-argument path is therefore a no-op discovery run after setup, not an implicit brute-force scan.

For regular discovery, `feedWordlist` derives variants from each line and sends them to a bounded `checkPool`. `run` flushes those checks before invoking `runBruteForce`. Both use the same `seen` set. `--resume` is restricted to brute-only mode and cannot be combined with benchmark, words, browse, or update. Brute work is checkpointed in batches only when resume is enabled. See [`main.go` (mode dispatch)](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/main.go#L484-L580), [`main.go` (candidate variants)](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/main.go#L307-L340), and [`bruteforce.go`](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/bruteforce.go#L44-L178).

## Target request and proxy flow

1. `runWork` creates the direct `http.Client`, the shared `requestLimiter`, and, unless proxies are off or the dashboard is running, calls `loadProxyPool`. The direct transport uses `http.ProxyFromEnvironment`. Proxy peers each get a separate client and transport pinned to that peer. See [`main.go`](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/main.go#L484-L518) and [`main.go:newClient`](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/main.go#L369-L399).
2. `checkPool` workers call `checkProviderCompany`. Update workers call `updateProviderJobs`. Provider implementations call `acquireLease`, wait on the same request limiter, issue a context-bound HTTP request, then release the lease with an outcome. Company checks and job fetches therefore use the same pool and limiter paths. See [`bruteforce.go`](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/bruteforce.go#L28-L84), [`providers.go`](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/providers.go#L128-L218), and [`proxy_pool.go`](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/proxy_pool.go#L930-L957).
3. `requestLimiter` applies the configured requests-per-second rate limiter to provider requests. Its burst is `int(rps)`, floored to one. A destination cooldown clamps the burst to one while active, and waits are context-cancellable. The shared cooldown starts only when the effective cooldown is positive. `--cooldown` and a valid `Retry-After` contribute to that duration. With both absent or zero, a status retry uses its normal backoff without a limiter cooldown. Source-list downloads and proxy health and collection probes do not use this limiter. See [`providers.go`](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/providers.go#L34-L127).
4. `fetchProviderResponse` is the shared response loop for Lever, Lever EU, Workable, and Ashby. It tries up to four outer attempts. Transport errors and 5xx responses retry with a 500 ms exponential backoff. Each attempt reacquires a pool lease, so a retry may use another peer. This includes ambiguous transport errors and 5xx responses. A 429 marks a proxy lease rate-limited and immediately continues to another eligible lease when using a pool. In direct mode it calls `recordRateLimit`, which pauses the provider only after the cross-route threshold is reached. Destination-stop responses (403, 406, 401, 407, 451, and recognized challenge responses) stop the provider immediately. Other 4xx statuses return an error without an additional retry. See [`providers.go`](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/providers.go#L225-L315). Greenhouse has its own check and job-fetch loops.

### Pool eligibility, leasing, and outcomes

`decodeProxyList` accepts a bare array or an object containing a decodable entry array (`proxies`, then `data`, then other keys). `eligibleProxyEntries` keeps `alive` entries whose declared protocol is `http` or `socks5`, whose anonymity is blank or `elite`, and whose raw proxy URL is unique. `eligibleProxyEntries` sorts by descending `uptime`. The code parses a URL but does not reconcile its URL scheme with the separate `protocol` field.

At startup, `loadProxyPool` loads that one source and creates one peer client per eligible entry. **No startup probes are performed.** The pool is populated immediately from eligible entries.

`proxyPool.acquire` gives a peer to one request at a time. It prefers the least-recently-used peer that has passed both its reuse gap and cooldown. If all remaining peers are temporarily leased or cooling down, `proxyPool.acquire` waits and checks again until context cancellation or availability. If all peers have been evicted, `proxyPool.acquire` returns an error (fail-closed). There is no `--allow-direct-fallback` path.

`release` resets consecutive failures on success. Transport errors, 5xx responses, and rate-limited outcomes increment peer failure counters. The fifth consecutive failure evicts the peer and closes its idle connections when the release outcome is not rate-limited. A rate-limited release does not run the eviction check, so a later non-rate-limited failure can evict a peer whose counter has already reached the threshold. Rate-limited outcomes also set the peer cooldown to at least one second. The cooldown honors `Retry-After` and caps it at `--cooldown` when that value is positive. A zero `--cooldown` therefore disables the cap, not the one-second proxy cooldown floor. See [`proxy_pool.go`](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/proxy_pool.go#L455-L569), including `parseRetryAfter`.

### Provider-specific status behavior

- Greenhouse treats 429, 403, and 406 as rate limits in both company checks and job fetches. This mapping is deliberate. Greenhouse's service expresses throttling through 403 and 406 responses. With a proxy pool, those statuses cool down the leased peer and retry on another healthy lease. The retry uses the same four-attempt budget shared with transport and 5xx retries. Other unexpected statuses also retry on another route before the candidate fails. With direct mode, a rate-limited outcome only calls `recordRateLimit` and does not set a per-request cooldown. The cross-route breaker pauses the provider when at least five rate limits arrive within 60 seconds. With multiple usable peers, the implementation therefore moves a retry to another egress after those statuses. The code does not distinguish an access-control response from a per-egress rate limit for Greenhouse. See [`provider_greenhouse.go`](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/provider_greenhouse.go#L27-L133), [`providers.go`](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/providers.go#L158-L209), and [`jobs.go`](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/jobs.go#L204-L302).
- The other provider implementations use `fetchProviderResponse`. A 429 is treated as rate-limited and may retry via another pool lease. A 403, 406, 401, 407, 451, or recognized challenge response is a destination-stop signal and stops the provider for the run. Other 4xx statuses return an error after one attempt. A provider stop blocks queued company checks. In brute mode, the run stops instead of requeueing candidates past the stop. The 403 and 406 stop rule is the generic-provider rule. Greenhouse is the provider-specific case. Its service expresses rate limiting as 403 and 406 responses.
- Direct mode means no explicit `proxyPool`. The direct client's `ProxyFromEnvironment` setting still applies if the process environment configures a proxy.

## Proxy refresh and filter (implemented)

`proxy refresh` in `proxy_refresh.go` fetches from four built-in public sources (HProxy, Proxifly, ProxyScrape, and Geonode) concurrently. It parses their JSON and text formats, filters to eligible credential-free entries, and writes one normalized JSON object to stdout or `-o FILE`. The output includes `retrievedAt`, per-source counts and errors, and a `proxies` array of normalized entries.

`proxy filter` in `proxy_filter.go` live-checks a list against a neutral connectivity endpoint through CONNECT tunnels. It never contacts job-board destinations. It writes proven routes with measured attempt statistics (`requests`, `successes`, `failures`, and `response_ms`) in the same JSON list shape, strongest first. Dead candidates can be parked with `--failures FILE` in a review file whose entries are marked `alive: false`.

## Test seams and coverage

Tests are in the root package and use in-memory pools, custom `http.RoundTripper` implementations, and `httptest.Server`. CLI tests exercise flag parsing and validation through `newRootCommandWithRunner`. No test starts a live network run.

- [`proxy_pool_test.go`](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/proxy_pool_test.go#L48-L295) tests exclusive leases, LRU choice, reuse gaps, cooldown floor and cap, eviction, fail-closed behavior, cancellation, and `Retry-After` parsing.
- The same file tests list filtering, Geonode mapping, URL fetching, tunnel probing, collection output and curation, saved-list round trips, and provider and pool request outcomes. `rotationTestProvider` is a test implementation of `jobBoardProvider` that exercises the generic response loop. In particular, it asserts generic-provider 429 rotation and Greenhouse 403 and 406 rotation.
- [`providers_test.go`](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/providers_test.go#L162-L394) covers provider-specific status handling and limiter cooldown behavior. It asserts generic-provider 403 and 406 stops and challenge-header stops. [`bruteforce_test.go`](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/bruteforce_test.go#L305-L438) covers the shared check path, retries, destination stops, and shutdown after cancellation.
- [`cli_test.go`](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/cli_test.go) tests CLI flag combinations, compatibility, and legacy flag behavior.
- Useful existing seams for changes are `jobBoardProvider`, `fetchProviderResponse`, `loadProxyPool` and `fetchProxyListEntries`, `eligibleProxyEntries`, `proxyPool.acquire` and `release`, and the injectable `http.RoundTripper` clients used by tests.

## Verified gaps and documentation boundaries

**Verified from code at the pinned revision:** proxy gathering is an explicit one-shot command (`proxy refresh` and `proxy filter`), not part of startup or discovery. There is no source registry, freshness policy, local TTL cache, periodic list refresh, or automatic pool replacement. The CLI has no separate opt-in automatic-proxy mode (`--proxy-mode auto`). Source requests have separate code paths but no configured source-request rate or total-work budget. Target request limits are shared across workers and do not increase with proxy count, but status-triggered retries use another proxy as described above.

`README.md` accurately describes the current CLI and proxy machinery. Generic providers stop on 403 and 406. Greenhouse deliberately treats those statuses as rate limits because its service uses them for throttling. Neither the docs nor the code enforce whether a destination permits a proxy. The status distinctions above are code facts, not an endorsement or proposal.

The current tests establish the listed local behavior. They do not prove compatibility with live proxy-list providers, source terms, destination policies, or browser and challenge response classification. The pinned behavior is grounded in the source files linked above. No claim is made about later commits.
