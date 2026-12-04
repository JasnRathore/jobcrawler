# Automatic proxy gathering: implementation brief

This brief reconciles the requested feature with the current crawler behavior. [CURRENT_STATE.md](CURRENT_STATE.md) is the as-is baseline. [PRODUCT.md](PRODUCT.md) is the authority for user-visible behavior. [TECH.md](TECH.md) is the authority for architecture and validation. If this brief conflicts with either, update the authoritative document first rather than implementing from the conflict.

## Status

The CLI uses Cobra with one command per task: `discover words`, `discover brute`, `update`, `dashboard`, `bench`, and `proxy refresh` or `proxy filter`. The old root mode flags and disabled collection flags were removed.

`proxy refresh` and `proxy filter` are implemented as Cobra subcommands. They gather from four public sources and live-check against a neutral endpoint without probing job boards.

Automatic source retrieval and its integration into discovery are deferred. The current implementation covers these capabilities:

- Cobra CLI compatibility.
- Manual proxy routing with fail-closed behavior and no `--allow-direct-fallback` path.
- The `proxy refresh` and `proxy filter` subcommands.
- LRU rotation with cooldown and eviction.

The deferred capabilities are a source registry, a TTL cache, background refresh, `--proxy-mode auto`, and cache reuse across runs. PRODUCT.md and TECH.md describe them. They are not scheduled.

## Problem

The crawler requires users to run `proxy refresh` and `proxy filter` explicitly, then pass the resulting file to `--proxies`. This is a manual multi-step process. The deferred automatic mode would gather public proxy candidates, reuse recent candidates, and make them available to authorized job-board discovery runs. That automation is not currently being implemented.

The implemented subset has these limits:

- It does not automatically retrieve proxy sources on startup.
- It does not maintain a local TTL cache of gathered proxies.
- It does not auto-select proxies for discovery runs.
- It requires an explicit `--proxies` file for any proxied run.

## Behavior decisions

The detailed behavior contract for the deferred automatic mode lives in PRODUCT.md. TECH.md and [tasks/plan.md](../../tasks/plan.md) describe the Cobra command design, source and cache boundaries, route policy, library choices, and migration and test plan for the implemented subset.

Two decisions are easy to misread:

- Status classification is provider-aware. Greenhouse reports rate limiting with `403` and `406`, so its adapter treats those as rate limits. Other providers treat `403` and `406` as access-control stops.
- No HTTP status changes egress. The deferred policy stops the provider on `429`, on Greenhouse `403` and `406` rate limits, and on provider-classified access-control responses. The shipped manual pool still rotates after `429` and `5xx` and is scheduled to change only with the deferred design.

## Testing

The test contract and current test seams are defined in TECH.md. Tests assert observable CLI and request behavior through deterministic source fixtures and fake providers. They do not depend on live proxy lists or job-board endpoints.

## Out of scope

- Bypassing destination controls.
- Adding request volume through proxy rotation.
- Collecting private or protected data.
- Proxy reliability, anonymity, or security guarantees.
- Automatic source retrieval, a TTL cache, a background gatherer, and `--proxy-mode auto`. These are deferred.
- Creating or publishing a GitHub issue.

## Further notes

CURRENT_STATE.md documents the as-is implementation with pinned code references. It separates implementation facts from README and DESIGN claims. Do not infer that existing retry behavior is an accepted product requirement. The proposed destination policy intentionally changes it.

The user provided these source references for manual `proxy refresh` use:

- [HProxy free proxy list API](https://hproxy.com/docs/free-proxy-list)
- [Proxifly free proxy list](https://github.com/proxifly/free-proxy-list)
- [ProxyScrape public API](https://docs.proxyscrape.com/api-reference/public-api/get-proxy-list)
- [Geonode free proxy list](https://geonode.com/free-proxy-list)
