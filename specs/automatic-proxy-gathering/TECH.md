# Automatic proxy gathering and use: technical plan

## Context

Research is pinned to commit [`f536384f8bb96083c4a6d3b121e2948e24aa946a`](https://github.com/JasnRathore/jobcrawler/commit/f536384f8bb96083c4a6d3b121e2948e24aa946a).

## Implementation status

**The Cobra migration is complete.** The CLI uses `github.com/spf13/cobra v1.10.2` as its command framework. It exposes one command per task: `discover words`, `discover brute`, `update`, `dashboard`, `bench`, and `proxy refresh` or `proxy filter`. The old root mode flags and disabled collection flags were removed.

**Proxy refresh and filter are implemented** as Cobra subcommands in `proxy_refresh.go` and `proxy_filter.go`. The subcommands do the following:

- Fetch from HProxy, Proxifly, ProxyScrape, and Geonode concurrently.
- Normalize formats to a common JSON schema.
- Live-check against a neutral connectivity endpoint, not job boards.
- Write proven routes with measured statistics.

**Automatic source retrieval and its integration into discovery are deferred.** This document describes the proposed design for the full feature. The current implementation intentionally covers only the safe subset.

| Capability | Status | Code |
|---|---|---|
| Cobra root command and legacy invocations | Implemented | `main.go` |
| `proxy refresh` (gather four sources) | Implemented | `proxy_refresh.go` |
| `proxy filter` (neutral-endpoint live check) | Implemented | `proxy_filter.go` |
| Fail-closed `--proxies` routing with LRU rotation | Implemented | `proxy_pool.go` |
| `--proxy-mode auto`, source registry, TTL cache | Deferred | none |
| No egress switch on HTTP 429 or 5xx, with provider-aware 403 and 406 classification | Partial | `providers.go`, `provider_greenhouse.go` |

The partial row reflects shipped `429` and `5xx` rotation. Provider-aware `403` and `406` classification is already implemented.

- [`main.go` (63-92)](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/main.go#L63-L92) calls `newRootCommand().Execute()` with typed flags bound to `cliOptions`.
- [`main.go` (180-220)](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/main.go#L180-L220) registers all flags, including legacy and deprecated ones, with clear help text.
- [`main.go` (484-580)](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/main.go#L484-L580) runs word-list candidates before brute-force candidates through the same check pool.
- [`bruteforce.go` (18-61, 86-123, 180-244)](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/bruteforce.go#L18-L61) owns the bounded candidate queue, workers, retries, and checkpoints.
- [`proxy_pool.go` (153-181, 295-374)](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/proxy_pool.go#L153-L181) defines pool state and loads explicit lists **without startup probes**.
- [`proxy_refresh.go`](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/proxy_refresh.go) implements the `proxy refresh` subcommand.
- [`proxy_filter.go`](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/proxy_filter.go) implements the `proxy filter` subcommand.
- [`providers.go` (51-116, 225-303)](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/providers.go#L51-L116) applies request limiting and retries. Current proxied behavior can rotate after a `429`. That behavior conflicts with the product policy and must not be carried forward in the automatic mode. [`proxy_pool_test.go` (776-838)](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/proxy_pool_test.go#L776-L838) and [`bruteforce_test.go` (477-527)](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/bruteforce_test.go#L477-L527) currently codify that rotation.
- [`providers.go` (128-169)](https://github.com/JasnRathore/jobcrawler/blob/f536384f8bb96083c4a6d3b121e2948e24aa946a/providers.go#L128-L169) provides provider registration and lookup seams.

Current code supports user-supplied proxy lists through `--proxies` and the explicit `proxy refresh` and `proxy filter` commands. It does not automatically discover sources or refresh a cache. `proxy filter` probes candidates against a neutral endpoint. The automatic path avoids adding a fanout of probes to destination job boards.

Additional behavior affects the migration. With a proxy pool, generic provider requests rotate after `429`. Greenhouse also treats `403` and `406` as rate limits because its service expresses rate limiting as blocks. This is a Greenhouse-specific mapping, not a generic rule. Generic-provider `403` and `406` responses stop the provider instead of requeueing. `5xx` responses mark a peer failed and retry through another egress. The proposed policy changes the `429` and `5xx` paths. HTTP responses never cause egress switching, and destination restrictions stop new provider work. The policy keeps the Greenhouse mapping and stops the provider instead of rotating egress.

## Implemented changes (current state)

### Cobra CLI migration (complete)

- Migrated from the `flag` package to `github.com/spf13/cobra v1.10.2`.
- The root command preserves root discovery invocations: `crawler --words ...`, `crawler --brute ...`, provider flags, and `go run .` compatibility.
- Typed flags are bound to the `cliOptions` struct via `StringVar`, `IntVar`, `BoolVar`, and `DurationVar`.
- Validation runs in `PreRunE` and `RunE`. No package-global mutable flag state remains.
- Provider defaults, the explicit-provider requirement for word mode, help and error behavior, checkpoint behavior, and interrupt handling are preserved.
- The old mode and collection flags were removed. The work commands keep `--workers`, `--rps`, `--timeout`, `--cooldown`, `--proxies`, `--proxy-reuse-min`, `--proxy-failures`, and `--proxy-save`.

### Proxy refresh subcommand (complete)

- `crawler proxy refresh` fetches from HProxy, Proxifly, ProxyScrape (HTTP and SOCKS5), and Geonode concurrently.
- It parses JSON and text formats and normalizes them to a common schema.
- It filters to eligible credential-free entries: `alive`, `http` or `socks5`, and `elite` or no anonymity value.
- It writes normalized JSON to stdout or `-o FILE` with a temporary-file rename for atomic writes.
- The output includes `retrievedAt`, per-source counts and errors, and a `proxies` array.
- The default `--limit` is 500. The maximum is 2000. `--source` replaces the built-in set with one HTTPS JSON source.
- Flags: `-o/--output`, `--source`, `--limit`, and `--timeout`.

### Proxy filter subcommand (complete)

- `crawler proxy filter` live-checks a list against a neutral connectivity endpoint.
- It uses CONNECT tunnels and never contacts job-board destinations.
- Each entry gets `--rounds` HTTPS requests. The default is 2.
- A candidate survives on its first success by default. `--all-rounds` requires every attempt to pass.
- It writes proven routes with measured statistics (`requests`, `successes`, `failures`, and `response_ms`) in the same JSON shape, strongest first.
- `--failures FILE` parks dead candidates marked `alive: false`.
- Flags: `-o/--output`, `--failures`, `--rounds`, `--all-rounds`, `--concurrency`, `--timeout`, and `--unique-hosts`.

### Fail-closed manual routing (complete)

- `--proxies` loads eligible entries as routes without startup probes.
- Requests rotate with LRU across healthy routes, with a per-route reuse gap and cooldown.
- A route is evicted after `--proxy-failures` consecutive failures. The default is 5.
- Pool exhaustion stops the run (fail-closed). The run has no `--allow-direct-fallback` path.
- `--proxy-save` snapshots surviving peers with observed stats every 5 minutes and on shutdown.

## Proposed changes (deferred, not being implemented)

The following changes describe the **full automatic-gathering design**, which is **deferred**. They are preserved here for future reference but are not part of the current implementation plan.

### CLI structure and compatibility (deferred)

- Add opt-in `--proxy-mode auto` and explicit source selection. An explicitly supplied `--proxies` value conflicts with `--proxy-mode auto`. When mode is off, supplying `--proxies` keeps the legacy manual input format. In auto mode, `--proxy-sources` may include local files and configured remote sources. Keep the existing default `off`, `--proxy-save`, and `--collect-proxies` flag distinct during migration. Re-introduce `--allow-direct-fallback` as opt-in and disabled by default.
- Manual `--proxies` lists become candidate sets from which one route is selected and pinned per run. Startup and per-candidate probes are already retired. The current LRU distribution across peers is intentionally retired by the deferred design. Keep these behavior changes explicit in CLI help and README migration notes. **The shipped `--proxies` path still rotates LRU across all healthy peers. Pinning belongs to the deferred auto-mode design.**

### Source retrieval and cache (deferred)

- Add a `ProxySource` interface that fetches a bounded result set with context cancellation and returns normalized proxy candidates plus source metadata. Keep source-specific response handling in adapters. Share schema validation, size limits, count limits, deduplication, and endpoint normalization.
- Initial defaults are HProxy JSON (`/api/proxy-list?format=json`) and Proxifly static files. HProxy requests always set an explicit `limit` and avoid `recent=true` by default. Its docs describe a 120-request/minute fair-use limit and `Retry-After`. ProxyScrape and Geonode are supported only after explicit selection until a stable contract and source-use terms are confirmed. **The shipped `proxy refresh` command currently gathers all four sources by default. Restricting the auto-mode default set is part of this deferred design.**
- ProxyScrape documents `skip` and `limit` pagination up to 2,000 records, but no list response schema or rate limit. Geonode's cited page does not formally document the observed endpoint or its response schema. Current code has a parser based on observed fields, not a stable contract. Keep fixture-backed adapters and conservative request ceilings for both.
- Use only configured HTTPS source hosts. Reject redirects to unsupported hosts and source or proxy URLs containing userinfo. Local files remain a distinct source type. Reuse the current 10-second `--timeout` default and 16 MiB response cap unless the caller configures a smaller source-specific bound. Cap each source refresh at 2,000 normalized candidates and four pages of at most 500 records. HProxy always supplies an explicit `limit` no greater than 500. Reject an over-cap or invalid source result rather than silently truncating it. Permit at most two concurrent source adapters and one retry for transport or 5xx errors per refresh. Honor source `Retry-After`. A source 429 ends that source's refresh window and never changes target routing. Default refresh and cache freshness is 30 minutes. Never log credentials embedded in endpoint data. Auto-cache records never contain credentials. Explicit manual-proxy credential handling remains separate and unchanged, with redaction in logs.
- Use a versioned cache with per-source retrieval and expiry metadata, written atomically in the OS user-cache directory by default and configurable by path. Preserve the last valid cache if refresh fails or is empty. Expired entries remain visible in status but are ineligible. Keep retrieval time, source-reported check time, and observed transport outcome separate.
- Normalize a candidate to source identifier, credential-free proxy endpoint, supported transport, retrieval time, optional source-claimed check time, latency, and anonymity, and a minimal availability state. Keep source claims distinct from transport verification. The per-run route records one selected endpoint and source and remains pinned. It is not reconstructed from health claims after the run begins.
- Gathered entries are added to the candidate set until the first target request is dispatched. At that point select one eligible proxy deterministically and pin it for the entire run. Subsequent refreshes update the cache for a later invocation. They do not rebalance or replace an active route.
- Do not probe candidates against job-board endpoints in automatic mode, manual-list mode, or `proxy filter`. Collection gathers and normalizes source records without target-provider fanout. If a later health check is required, require an operator-controlled endpoint and an explicit budget.

### Routing and rate policy (deferred)

- Keep one process-wide aggregate target-request limiter and the existing bounded attempt budget across providers, workers, direct or proxy routes, and retries. Every retry consumes a limiter token. Add provider-specific caps only as stricter child limits. The effective rate is never higher than the global cap or an applicable lower published or configured destination limit. Unknown limits are not increased by proxy count. Source retrieval has separate bounded concurrency and does not occupy crawl workers.
- Add a bounded candidate-dispatch gate in front of crawl workers. The gate holds pending candidates and dispatches a check only after it selects one eligible run route or an explicitly permitted direct route. Waiting for source refresh or initial route selection occurs outside crawl workers. The selected route is shared by the run's workers. Do not LRU-balance requests across proxy egresses. Once target traffic starts, only a transport failure proven to precede sending may select and pin a replacement proxy. A retry releases its worker before bounded backoff and re-enters dispatch with the same attempt budget.
- Keep provider-run control state shared across workers: active, provider-stopped with a reason, or canceled. Record a valid target `Retry-After` for reporting and a later-run recommendation. Do not persist a target stop as a hidden automatic retry timer.
- Treat `429` as a provider-wide stop for the current run. Issue no new requests to that provider. Report a valid `Retry-After` as the earliest recommended retry time. Do not automatically resume the provider or change egress. Classify `403` and `406` through the provider adapter. Greenhouse maps them to rate limiting because its service uses those statuses for throttling. Other adapters map them to access-control stops. A challenge or other explicit access-control response is always a provider-wide stop. Stop dispatching queued work and cancel in-flight work where possible. Already-sent requests cannot be recalled. Do not mark unprocessed candidates complete or checkpoint past them.
- An HTTP response of any status, including `5xx`, never triggers egress switching. A `5xx` uses the bounded retry policy on the pinned route. Switch to another proxy only when transport classification proves the target request could not have reached the destination. One example is a failed connection to the proxy before sending. Ambiguous timeouts do not switch egress. If the transport cannot prove the request was not sent, it must not classify the failure as safe for an alternate egress.
- Keep `--allow-direct-fallback` off by default. At initial route selection, prefer an eligible proxy. If none exists and direct fallback is explicitly allowed, pin direct for the entire run. Otherwise, when auto refresh is pending, the dispatch gate waits outside crawl workers. If refresh completes empty or a manual pool is exhausted, stop the provider visibly without advancing affected candidate checkpoints. After target traffic begins, never fall back from a pinned proxy to direct, even when the flag is enabled. Stop if no safe proxy replacement is possible.
- Keep candidate generation, order, duplicate suppression, word-before-brute sequencing, checkpoints, and `--resume` semantics independent from source-refresh tasks. Existing bounded-queue backpressure remains. Source work never blocks candidate generation.
- Separate source-refresh status from route status. Report cache age, eligible or transport-verified state, fallback permission, and provider stop reason without per-candidate output.
- Use contexts for source fetch, crawl, and shutdown. Cancellation closes transports and waits for bounded background tasks.

### Go libraries and module boundaries (deferred)

- Add `github.com/spf13/cobra` for the CLI. `pflag` is brought in transitively. Do not add Viper unless a config-file feature is approved. The current command can be expressed with typed flags and existing environment conventions. **Already done.**
- Continue using the standard library `context`, `net/http`, `encoding/json`, and structured `log/slog`. Retain the existing `golang.org/x/time/rate` for the shared limiter. Add no new proxy or parsing dependency without a concrete format need.
- Keep command parsing in a CLI package, provider and source adapters behind narrow interfaces, and routing policy separate from proxy-source retrieval. The deletion test for each new module is whether removing the module would concentrate proxy-specific logic without making the command or request path harder to understand.

### Source references and uncertainty

- [HProxy free proxy list API](https://hproxy.com/docs/free-proxy-list): documents JSON, text, and CSV formats, filters, pagination, a 120-request/minute fair-use limit, and `Retry-After`. Always specify `limit`. Its omitted default returns the full matching set.
- [Proxifly free proxy list](https://github.com/proxifly/free-proxy-list): publishes static protocol and country list files in multiple formats and claims frequent refreshes. The README does not make a retrieved list a health guarantee or specify a static-download rate limit.
- [ProxyScrape public API](https://docs.proxyscrape.com/api-reference/public-api/get-proxy-list): documents filters and `skip` and `limit` pagination (maximum 2,000), but not the list response schema or request-rate limit. Keep it opt-in and fixture-backed.
- [Geonode free proxy list](https://geonode.com/free-proxy-list): the cited page provides proxy metadata but does not document the observed JSON endpoint, schema, pagination, or rate limit. Keep it opt-in and fixture-backed. Current parser behavior is an observed implementation assumption, not a vendor contract.

Provider documentation and claims do not establish that a candidate is reachable, private, safe, or allowed by a destination. Confirm source-use terms and test pinned fixtures before enabling any adapter by default.

## Testing and validation

Map the tests to `PRODUCT.md` invariants for the **implemented** subset.

- **Compatibility and mode isolation (PRODUCT 1, 5, 19, 21):** command-level tests for help and no-argument defaults, legacy root invocation, provider defaults, words-only provider validation, and both proxy subcommands. Manual pool loading sends no target probes. LRU distribution remains in the shipped manual pool and is retired only by the deferred design. **Implemented in `cli_test.go`, `proxy_refresh_test.go`, `proxy_filter_test.go`, and `proxy_pool_test.go`.**
- **Non-blocking operation (PRODUCT 3-6, 12, 16):** not applicable to the implemented subset because no automatic source work exists.
- **Source correctness (PRODUCT 2, 7-8, 13-15, 20):** adapter fixtures for each enabled format in `proxy_refresh.go`. HProxy uses an explicit `limit` and no `recent=true`. Test malformed and oversize responses, record and page caps, unsupported protocols and redirects, and no target-provider probe fanout in any proxy mode. **Implemented in `proxy_refresh_test.go`, `proxy_filter_test.go`, and `proxy_pool_test.go`.**
- **Routing policy (PRODUCT 8-12):** table tests across providers for connect failure before send, ambiguous timeout, 429 with and without `Retry-After`, 403, 406, challenge, and 5xx. Assert one pinned route across concurrent workers and no LRU distribution or refresh-driven route change. Only proven pre-send failures can select a replacement. Every attempt consumes the shared limiter, and effective rate is bounded by the global and lower provider caps. A provider stop blocks queued work across routes and cancels in-flight work where possible. Direct routing stays pinned only when explicitly selected. **Partially implemented in `proxy_pool_test.go` and `providers_test.go`. Full policy enforcement is deferred.**
- **Progress and cancellation (PRODUCT 5, 6, 10, 16):** cancel during route acquisition, in-flight request, and brute batch. Assert prompt shutdown and no checkpoint past unfinished candidates. Verify only brute-only `--resume` runs continue from saved checkpoints. **Implemented in `bruteforce_test.go` and `proxy_pool_test.go`.** No test exercises the full `runWork` word-before-brute sequence or a combined-run restart.
- **Security and status (PRODUCT 17-18, 20, 22):** reject userinfo in automatic source and proxy URLs. Test that no credentials, cookies, destination URL, response body, or headers reach the auto cache or logs. Source requests stay on configured HTTPS hosts. Source refresh and routing states are reported separately. Preserve manual credential behavior while redacting logs. **Partially implemented. Full enforcement is deferred.**
- Use `httptest.Server`, deterministic source fixtures, and fake providers at existing provider and check-pool seams. Run focused Go tests for CLI, source and cache, destination policy, and mixed words and brute workflows, then the full Go suite.

## Parallelization

The **implemented** work is complete and does not require parallelization. The deferred automatic-gathering work would be large enough for isolated worktrees, but CLI integration and request policy must merge after their contracts are agreed. Keep this spec branch as the integration branch. Have each local agent open a focused PR against it, then integrate and run cross-cutting compatibility tests.

```mermaid
flowchart LR
  contract[Agree CLI and policy contracts] --> cli[Cobra compatibility migration done]
  contract --> sources[Source adapters and cache deferred]
  contract --> policy[Destination rate and route policy deferred]
  cli --> integrate[Integrate and cross-test done]
  sources -.-> integrate
  policy -.-> integrate
```

- **CLI agent:** complete. Owns the command package, root compatibility, and CLI tests.
- **Source agent:** deferred. Would own the source interface and adapters, normalized records, cache, and source tests.
- **Policy agent:** deferred. Would own provider cooldown and route policy and tests that prohibit egress switching on rate-limit and access-control responses.

## Risks and mitigations

- **Untrusted public proxies and source hosts:** do not carry credentials or private data. Restrict source requests and validate formats. Use only authorized public-board traffic. **Mitigated in the implemented subset by the explicit `proxy refresh` and `proxy filter` workflow.**
- **Source schema drift:** bound response size and record count, validate pinned fixtures, and isolate adapter failures. Keep the last valid cache without claiming stale data is healthy. **Deferred.**
- **Behavioral regression in current modes:** preserve root flags and the candidate pipeline. Test mixed `--words` and `--brute` behavior and checkpoints. **CLI flags and checkpoints are validated in `cli_test.go` and `bruteforce_test.go`. The mixed discovery sequence has no integration test.**
- **Destination throttling and access controls:** remove proxy switching after any HTTP response. Stop provider work on restriction signals. Test that queued or retried work cannot bypass the stop. **Deferred.**
- **Library migration scope:** introduce Cobra incrementally and avoid coupling CLI framework migration to proxy-source behavior. **Complete.**
