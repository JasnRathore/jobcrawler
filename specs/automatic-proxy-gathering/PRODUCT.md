# Automatic proxy gathering and use

Status: deferred. This document describes the automatic proxy mode that is not implemented. The shipped proxy features are the `proxy refresh` and `proxy filter` subcommands plus explicit `--proxies` routing. See [SPEC.md](SPEC.md) for the implemented subset and [TECH.md](TECH.md) for the architecture.

## Summary

An optional automatic mode gathers public proxy candidates, reuses recent candidates, and makes them available to authorized job-board discovery runs. Proxy work must not change candidate ordering or checkpoints. It must not increase the crawler's aggregate request budget. It must not switch egress in response to destination rate limits or access controls.

## Goals

- Reduce manual proxy-list upkeep for users who are permitted to route crawler traffic through proxies.
- Keep existing direct, manual-proxy, word-list, and brute-force invocations predictable and compatible.
- Make source and proxy health failures visible without turning them into discovery failures.

## Non-goals

- Bypassing destination rate limits, access controls, or provider terms.
- Using proxies for authenticated, credential-bearing, or otherwise sensitive traffic.
- Guaranteeing that a public proxy is private, trustworthy, or usable merely because a list marks it alive.

## Behavior

1. With automatic proxy mode disabled, existing commands retain their current direct or manual-proxy behavior. The user must explicitly opt in to automatic source retrieval.

2. Automatic mode is opt-in. HProxy and Proxifly are the initial default sources. ProxyScrape and Geonode require explicit source selection until their response contracts, request limits, and terms are confirmed. Source data is treated as untrusted input.

3. Automatic mode reads only cache entries within the configured freshness limit (30 minutes by default). It may select a route from eligible cached candidates immediately while source refresh runs in the background. A missing, empty, expired, or unreadable cache never changes candidate generation or ordering. The user receives a concise status notice when dispatch is waiting for a permitted route.

4. Fresh source results are parsed and deduplicated as they arrive. Before the first target request, they may be selected as the run's route. Once a target request has been sent, later source results update the cache for a future run and do not change the active route. Source retrieval uses a small bounded budget separate from crawl workers and does not consume the aggregate target-request rate budget.

5. Proxy discovery never adds, removes, reorders, retries, or checkpoints company candidates. When `--words` and `--brute` are combined, words are still processed first and brute mode still skips candidates already submitted from the word list.

6. Proxy work never holds a crawl worker while waiting on a source refresh or route. A bounded pending-candidate queue applies normal backpressure. If no permitted route is available, lookup dispatch pauses without marking affected candidates complete or advancing past them in a checkpoint. Source timeouts, malformed responses, unsupported protocols, and individual source failures are reported and isolated.

7. A proxy candidate is eligible for route selection only when its endpoint uses a supported protocol. Its source retrieval must also be within the freshness limit, and the candidate must not be marked unavailable. An eligible candidate is not considered transport-verified until an ordinary authorized request succeeds through it. Provider-reported `alive`, uptime, anonymity, and latency values are hints, not guarantees.

8. The crawler selects one route for a run and pins target traffic to that route. It does not balance requests across proxies or change egress during the run. The one exception is a transport failure known to have occurred before the target request could reach the destination. No proxy mode fans out health-check requests to job-board providers. Transport health is learned from ordinary authorized traffic.

9. The crawler may select a different proxy only before target traffic begins. It may also do so after a transport failure that proves the target request could not have reached the destination. One example is a failure to connect to the proxy before sending. An ambiguous timeout or any HTTP response never triggers an egress switch. Once replacement occurs, that route is pinned for the remainder of the run. Every retry consumes the same target-request rate and attempt budgets as any other target request.

10. An HTTP `429` stops new requests to that provider for the current run. The crawler reports `Retry-After` as the earliest recommended time for a later run. It does not switch egress or automatically resume that provider in the same run. A `403` or `406` response is classified by the provider adapter. Greenhouse uses those statuses to report rate limiting, so the crawler treats them as rate-limit stops for Greenhouse. For every other provider, `403` and `406` are access-control stops. A challenge or other explicit access-control response is always a stop. Every stop ends that provider's work for the current run. No HTTP response triggers an egress switch. Queued provider work is stopped and in-flight work is canceled where possible. Already-sent requests cannot be recalled. Unprocessed candidates are never marked complete. Only brute-only runs using `--resume` resume from a saved checkpoint. Word-list and combined runs must restart from their input because they have no resume checkpoint.

11. One process-wide target-request rate limit and bounded attempt budget apply to every provider, worker, direct or proxy route, and retry. A lower provider-specific rate policy or published destination limit takes precedence. Adding proxies never multiplies the permitted request rate or worker count.

12. Direct fallback is disabled unless the user explicitly enables `--allow-direct-fallback`. Automatic source retrieval never grants direct-fallback permission. At initial route selection, an eligible proxy is preferred. If none exists and direct fallback is explicitly allowed, direct is pinned immediately. Otherwise, when an automatic refresh is pending, candidate dispatch waits cancellably outside the crawl workers for an eligible result. If refresh completes empty, or a manual pool is exhausted, that provider stops visibly. Direct fallback is never selected after target traffic has begun. Candidate generation never marks unprocessed candidates complete or advances a checkpoint. This is deferred behavior. The shipped CLI rejects `--allow-direct-fallback`; direct egress is selected with `--proxies off` until the deferred design lands.

13. The proxy cache is written atomically. An empty or invalid refresh never overwrites a prior valid cache. Cache records include source, retrieval time, normalized endpoint, and at most a minimal transport outcome and timestamp. Destination URLs, response bodies, headers, credentials, cookies, and other sensitive request details are never stored.

14. Source refresh respects documented API limits and `Retry-After`. It uses explicit response-byte, record-count, timeout, pagination, and refresh-frequency limits. HProxy requests always specify a record limit and do not request `recent=true` by default. Sources without a documented request limit or stable response contract remain opt-in and use conservative refresh settings. A source `429` backs off or disables that source only. It never changes target routing.

15. Retrieval age, provider-reported check age, and observed transport success remain distinct. Expired candidates are ineligible for a new route even if the source reports them alive. A route already pinned for a run is not changed solely because its cache entry expires. A failed refresh preserves the last valid cache but does not make expired records eligible for a later run.

16. Cancellation stops source fetches and proxy work promptly. Ctrl+C continues to use the crawler's normal shutdown and checkpoint behavior. A policy stop does not checkpoint past unfinished candidates. No background task keeps the process alive.

17. The CLI reports source-refresh state separately from routing state. It reports configured sources, refresh progress, cache age, and whether a proxy is eligible or transport-verified. It also reports whether lookup execution is direct, proxied, paused, or stopped, and the reason for each transition. It does not emit per-candidate status or expose proxy credentials.

18. Public proxies are untrusted third parties. Automatic mode is restricted to public job-board traffic the user is authorized to make. It never sends credentials, cookies, or private data through them. Built-in source requests disclose the caller's network address and are made only to explicitly supported source hosts.

19. The CLI uses one command per task. The old root discovery flags, the deprecated `--browse` alias, and the disabled collection flags were removed. `--proxies` and `--proxy-save` remain recognized on the work commands.

20. Source requests are restricted to configured HTTPS source hosts. Redirects to unsupported hosts are rejected. Local proxy-list files remain a distinct source type.

21. An explicitly supplied `--proxies` value and `--proxy-mode auto` are mutually exclusive. With proxy mode off, supplying `--proxies` retains the existing manual behavior. In auto mode, users may include local files through `--proxy-sources`.

22. Automatic source URLs and proxy candidate endpoints with URL userinfo are rejected before use or caching. Auto-cache entries and logs never contain proxy credentials. The existing manual-proxy mode remains separate and retains its current credential handling, with credentials redacted from logs.
