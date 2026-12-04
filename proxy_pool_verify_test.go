package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"testing"
	"time"
)

// The leasing contract is the crawler's proxy safety boundary: one request
// per peer at a time, no evicted peer is ever reused, and an exhausted pool
// fails closed with errProxyExhausted instead of falling back to direct.
//
// acquire and release are the only operations that mutate a proxyPool, and
// each runs entirely under p.mu. Every concurrent history is therefore
// equivalent to some sequential order of those two operations. Enumerating
// the sequential orders below checks the contract exhaustively inside the
// stated bounds.
//
// Out of scope: the blocking wait when every peer is leased. That path is
// covered by TestProxyPoolLeasesExclusivelyAndRotates.
const (
	leaseVerifyMaxDepth   = 10
	leaseVerifyNodeBudget = 500000
)

func TestVerifyProxyPoolLeasing(t *testing.T) {
	oldLogWriter := log.Writer()
	log.SetOutput(io.Discard)
	defer log.SetOutput(oldLogWriter)

	for _, peerCount := range []int{1, 2, 3, 4} {
		for _, maxFailures := range []int{0, 1, 2, 3} {
			peerCount, maxFailures := peerCount, maxFailures
			name := fmt.Sprintf("peers=%d/maxFailures=%d", peerCount, maxFailures)
			t.Run(name, func(t *testing.T) {
				harness := &leaseHarness{
					t:      t,
					seen:   make(map[string]struct{}),
					budget: leaseVerifyNodeBudget,
				}
				pool := newTestPool(proxyPoolConfig{maxFailures: maxFailures}, verifyPeerURLs(peerCount)...)
				harness.explore(pool, nil, map[int]bool{}, leaseVerifyMaxDepth)
			})
		}
	}
}

type leaseHarness struct {
	t      *testing.T
	seen   map[string]struct{}
	budget int
}

func (h *leaseHarness) explore(pool *proxyPool, path []string, held map[int]bool, remaining int) {
	if h.t.Failed() {
		return
	}
	h.check(pool, path, held)
	if remaining == 0 {
		return
	}
	state := leaseStateKey(pool, held, remaining)
	if _, ok := h.seen[state]; ok {
		return
	}
	h.seen[state] = struct{}{}
	h.budget--
	if h.budget < 0 {
		h.t.Fatalf("enumeration exceeded %d nodes; narrow the bounds in %s", leaseVerifyNodeBudget, h.t.Name())
	}

	if h.canAcquire(pool, held) {
		next := cloneProxyPool(pool)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		peer, err := next.acquire(ctx)
		cancel()
		nextPath := appendLeaseStep(path, "acquire")
		switch {
		case errors.Is(err, errProxyExhausted):
			if next.healthyPeers() != 0 {
				h.t.Fatalf("%s returned errProxyExhausted with %d healthy peers", leasePath(nextPath), next.healthyPeers())
			}
			if h.canAcquireAfter(next, map[int]bool{}) {
				h.t.Fatalf("%s returned errProxyExhausted while a peer was leaseable", leasePath(nextPath))
			}
		case err != nil:
			h.t.Fatalf("%s failed: %v", leasePath(nextPath), err)
		default:
			index, ok := peerIndex(next, peer)
			if !ok {
				h.t.Fatalf("%s returned a peer that is not part of the pool", leasePath(nextPath))
			}
			if held[index] {
				h.t.Fatalf("%s leased peer %d while it was already held", leasePath(nextPath), index)
			}
			if next.peers[index].evicted {
				h.t.Fatalf("%s leased evicted peer %d", leasePath(nextPath), index)
			}
			if !next.peers[index].inUse {
				h.t.Fatalf("%s did not mark peer %d in use", leasePath(nextPath), index)
			}
			nextHeld := copyHeldSet(held)
			nextHeld[index] = true
			h.explore(next, nextPath, nextHeld, remaining-1)
		}
	}

	for index := range pool.peers {
		if !held[index] {
			continue
		}
		for _, outcome := range []proxyOutcome{proxyOutcomeOK, proxyOutcomeRateLimited, proxyOutcomeFailed} {
			next := cloneProxyPool(pool)
			next.release(next.peers[index], outcome, 0)
			nextPath := appendLeaseStep(path, fmt.Sprintf("release(%d,%s)", index, outcomeLabel(outcome)))
			if next.peers[index].inUse {
				h.t.Fatalf("%s left peer %d in use", leasePath(nextPath), index)
			}
			nextHeld := copyHeldSet(held)
			delete(nextHeld, index)
			h.explore(next, nextPath, nextHeld, remaining-1)
		}
	}
}

func (h *leaseHarness) check(pool *proxyPool, path []string, held map[int]bool) {
	if h.t.Failed() {
		return
	}
	for index, peer := range pool.peers {
		if peer.inUse != held[index] {
			h.t.Fatalf("%s: peer %d inUse=%v but the holder set says %v", leasePath(path), index, peer.inUse, held[index])
		}
	}
	if got, want := pool.healthyPeers(), nonEvictedPeers(pool); got != want {
		h.t.Fatalf("%s: healthyPeers()=%d but %d peers are not evicted", leasePath(path), got, want)
	}
}

// canAcquire reports whether calling acquire now either returns a leaseable
// peer or exercises the fail-closed path. It never allows a call that would
// block on an in-use peer.
func (h *leaseHarness) canAcquire(pool *proxyPool, held map[int]bool) bool {
	if pool.healthyPeers() == 0 {
		return true
	}
	return h.canAcquireAfter(pool, held)
}

func (h *leaseHarness) canAcquireAfter(pool *proxyPool, held map[int]bool) bool {
	for index, peer := range pool.peers {
		if !peer.evicted && !held[index] {
			return true
		}
	}
	return false
}

func cloneProxyPool(src *proxyPool) *proxyPool {
	dst := &proxyPool{cfg: src.cfg, healthy: src.healthy, peers: make([]*proxyPeer, len(src.peers))}
	for index, peer := range src.peers {
		clone := *peer
		dst.peers[index] = &clone
	}
	return dst
}

func peerIndex(pool *proxyPool, peer *proxyPeer) (int, bool) {
	for index, candidate := range pool.peers {
		if candidate == peer {
			return index, true
		}
	}
	return 0, false
}

func nonEvictedPeers(pool *proxyPool) int {
	count := 0
	for _, peer := range pool.peers {
		if !peer.evicted {
			count++
		}
	}
	return count
}

func copyHeldSet(src map[int]bool) map[int]bool {
	dst := make(map[int]bool, len(src))
	for index, held := range src {
		dst[index] = held
	}
	return dst
}

func appendLeaseStep(path []string, step string) []string {
	next := make([]string, len(path)+1)
	copy(next, path)
	next[len(path)] = step
	return next
}

func leasePath(path []string) string {
	if len(path) == 0 {
		return "empty operation sequence"
	}
	return "operation sequence " + strings.Join(path, " -> ")
}

// leaseStateKey captures everything that changes future acquire and release
// decisions. The zero-duration config makes current time irrelevant: every
// reuse gap and cooldown is already expired.
func leaseStateKey(pool *proxyPool, held map[int]bool, remaining int) string {
	var b strings.Builder
	for index, peer := range pool.peers {
		fmt.Fprintf(&b, "%d:%t:%t:%d;", index, held[index], peer.evicted, peer.failures)
	}
	fmt.Fprintf(&b, "healthy=%d;remaining=%d", pool.healthy, remaining)
	return b.String()
}

func outcomeLabel(outcome proxyOutcome) string {
	switch outcome {
	case proxyOutcomeOK:
		return "ok"
	case proxyOutcomeRateLimited:
		return "rateLimited"
	case proxyOutcomeFailed:
		return "failed"
	}
	return "unknown"
}

func verifyPeerURLs(count int) []string {
	urls := make([]string, count)
	for index := range urls {
		urls[index] = fmt.Sprintf("http://verify-%d:80", index)
	}
	return urls
}
