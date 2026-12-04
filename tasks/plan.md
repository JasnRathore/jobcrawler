# Implementation plan: automatic proxy gathering

## Capability map

| Capability | Responsibility | Depends on | Status |
|---|---|---|---|
| `cobra-cli` | Preserve current root invocations while introducing Cobra. | none | Done |
| `safe-manual-route` | Use only explicitly configured manual routes and honor destination limits and restrictions. | `cobra-cli` | Done |
| `rotating-pool` | Lease every eligible supplied route exclusively with LRU rotation, evict dead routes, and stop the run (fail closed) on exhaustion. | `cobra-cli` | Done |
| `proxy-filter` | Live-check a supplied list against a neutral endpoint (never job boards). Write proven routes best-first and dead candidates marked not alive. | `rotating-pool` | Done |
| `proxy-refresh` | Gather and normalize the four built-in public lists for review. | `cobra-cli` | Done |
| `verification` | Update usage docs and verify CLI compatibility, route safety, and the full Go suite. | `rotating-pool` | Done |

## Safety boundary

This implementation intentionally excludes automatic retrieval and use of public proxies in word-list or brute-force discovery. Those features would automate routing third-party enumeration through public egresses. The previously drafted source-gathering and auto-discovery tickets remain deferred. This plan covers only CLI compatibility, explicit gathering, neutral-endpoint filtering, and fail-closed manual routing.

## Implementation constraints

- `PRODUCT.md` owns observable behavior for the deferred automatic mode. `TECH.md` owns design and validation.
- `CURRENT_STATE.md` is the as-is reference. Retain it as a historical baseline and update README to describe the new behavior.
- Do not fan out probes to job-board endpoints. A `429` cools its route and rotates, with a brief provider pause when many routes hit it. An access-control signal stops provider work. Rotation is for transport failures and evictions, never a way to switch egress after an access-control restriction.
- Direct fallback stays disabled. `--allow-direct-fallback` is rejected. Pool exhaustion stops the run instead of changing egress.
- Keep the aggregate target request budget unchanged.
- Do not add a source-waiting dispatch path.

## Integration checkpoints

1. Cobra root and existing CLI invocations remain testable. Done.
2. Manual proxy input does not trigger destination probes or access-control failover. Done.
3. Generic-provider access-control responses stop provider work. Rate limits rotate with a provider pause. Greenhouse deliberately treats `403` and `406` as rate limits because its service uses those statuses for throttling. Documented in `CURRENT_STATE.md`. Done.
4. Run focused tests, then `go test ./...` and `go vet ./...`. Done.
