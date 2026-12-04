---
name: verify-proxy-pool-leasing
description: Check the proxy pool's exclusive-lease, eviction, and fail-closed contract with an exhaustive bounded search over the real code. Use when a change touches `proxyPool.acquire`, `proxyPool.release`, peer eviction, pool health, release outcomes, or the `proxy_pool.go` leasing state.
---

# Verify proxy pool leasing

## The promise

Each proxy peer serves one request at a time, an evicted peer is never leased again, and a pool with no healthy peer fails closed instead of sending traffic direct. Breaking the first promise puts two concurrent requests on one egress and risks a provider ban. Breaking the second or third silently removes the routing guarantee the proxy feature exists to provide.

## Run

```sh
go test -run TestVerifyProxyPoolLeasing -count=1 .
```

Add `-race` when you changed locking or shared fields:

```sh
go test -race -run TestVerifyProxyPoolLeasing -count=1 .
```

The run takes under a second without `-race` and about two seconds with it. A pass prints `ok crawler`. A failure prints the shortest operation sequence that breaks the contract.

## What the check covers

The test enumerates every legal sequence of `acquire` and `release` operations up to depth 10, over pools of 1 to 4 peers and `maxFailures` of 0 to 3. After every operation it asserts:

- No peer is leased to two holders at once.
- A leased peer is marked `inUse`, and a released peer is not.
- An evicted peer is never returned by `acquire`.
- Once every peer is evicted, `acquire` returns `errProxyExhausted` and never a peer.
- `healthyPeers()` equals the number of non-evicted peers.

The enumeration is exhaustive for the leasing logic because `acquire` and `release` are the only mutating operations and each runs entirely under `p.mu`. Every concurrent history is therefore equivalent to some sequential order of the two operations.

## Bounds and what is not covered

- The configuration uses zero reuse gap, zero retry floor, and zero cooldown cap, so peer cooldowns and reuse-gap timing are out of scope. They are covered by `TestProxyPoolHonorsPerProxyReuseGap` and `TestProxyPool429CooldownFloorsCapsAndRotates`.
- The blocking wait when every peer is leased is out of scope. It is covered by `TestProxyPoolLeasesExclusivelyAndRotates`.
- Data-race freedom comes from the Go race detector on the full suite, not from this enumeration. Run `go test -race ./...` when concurrency changes.
- The search covers 1 to 4 peers. A bug that needs 5 or more peers is outside the bound.

## Read a failure

The failure names the operation sequence, for example `acquire -> acquire`. Replay it against `proxyPool` by hand if you need to. Each message maps to one broken guarantee:

- `leased peer N while it was already held`: two holders got the same peer.
- `leased evicted peer N`: the eviction skip in `acquire` stopped working.
- `did not mark peer N in use`: `acquire` returned a peer without recording the lease.
- `returned errProxyExhausted with N healthy peers` or `while a peer was leaseable`: the fail-closed check fires too early.
- `inUse=... but the holder set says ...`: the pool state and the recorded lease disagree.
- `healthyPeers()=... but ... not evicted`: the health counter drifted from the peer list.
- `returned a peer that is not part of the pool`: the model and the pool diverge, usually after a refactor.

## Real bug or modeling error

Treat a failure as a real bug when the printed sequence is a legal set of operations and every step matches the documented contract. Report it with the sequence and leave the test unweakened. If a change deliberately changes the contract, such as allowing a peer to serve two leases, update the stated promise and the test together, and say so in the change description.

A failure that only appears after an internal refactor, where the promise is unchanged, means the model needs to learn about a new state field. Add that field to the checks and to `leaseStateKey`, then rerun.

## Coverage record

- `proxy_pool.go`: `proxyPeer` (151-162), `proxyPoolConfig` (164-175), `proxyPool.acquire` (369-425), `proxyPool.release` (444-483), `proxyPool.healthyPeers` (486-490).
- `proxy_pool_verify_test.go`: `TestVerifyProxyPoolLeasing`, the `leaseHarness` walker, and its invariant helpers.
- `proxy_pool_test.go`: the shared `newTestPool` helper (24-31).
- Last confirmed against `f536384f8bb96083c4a6d3b121e2948e24aa946a`.

When any covered file changes after that commit, rerun the check. Move the sync commit forward only after confirming the enumeration still describes the new code.

## Update the check

- New release outcome: add it to the outcome list in `leaseHarness.explore`.
- New peer field that changes lease or eviction decisions: include it in `leaseStateKey` and in the invariant check.
- New pool counter: assert it against the peer list in `leaseHarness.check`.
- Larger bound to chase a suspected bug: raise `leaseVerifyMaxDepth` or `peerCount`, and watch the node budget.