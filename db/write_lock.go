package db

import (
	"context"
	"sync"
)

type priorityWriteLock struct {
	mu           sync.Mutex
	locked       bool
	priorityWait []*writeLockWaiter
	normalWait   []*writeLockWaiter
}

type writeLockWaiter struct {
	ready   chan struct{}
	granted bool
}

func (l *priorityWriteLock) Lock() {
	_ = l.LockContext(context.Background(), false)
}

func (l *priorityWriteLock) LockContext(ctx context.Context, priority bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	l.mu.Lock()
	if !l.locked && (priority || len(l.priorityWait) == 0) {
		l.locked = true
		l.mu.Unlock()
		return nil
	}

	waiter := &writeLockWaiter{ready: make(chan struct{})}
	if priority {
		l.priorityWait = append(l.priorityWait, waiter)
	} else {
		l.normalWait = append(l.normalWait, waiter)
	}
	l.mu.Unlock()

	select {
	case <-waiter.ready:
		return nil
	case <-ctx.Done():
		l.mu.Lock()
		if waiter.granted {
			l.mu.Unlock()
			return nil
		}
		if priority {
			l.priorityWait = removeWriteLockWaiter(l.priorityWait, waiter)
		} else {
			l.normalWait = removeWriteLockWaiter(l.normalWait, waiter)
		}
		l.mu.Unlock()
		return ctx.Err()
	}
}

func (l *priorityWriteLock) Unlock() {
	l.mu.Lock()
	if !l.locked {
		l.mu.Unlock()
		panic("unlock of unlocked priorityWriteLock")
	}
	l.locked = false
	l.dispatchLocked()
	l.mu.Unlock()
}

func (l *priorityWriteLock) dispatchLocked() {
	var waiter *writeLockWaiter
	if len(l.priorityWait) > 0 {
		waiter = l.priorityWait[0]
		l.priorityWait[0] = nil
		l.priorityWait = l.priorityWait[1:]
	} else if len(l.normalWait) > 0 {
		waiter = l.normalWait[0]
		l.normalWait[0] = nil
		l.normalWait = l.normalWait[1:]
	}
	if waiter != nil {
		l.locked = true
		waiter.granted = true
		close(waiter.ready)
	}
}

func removeWriteLockWaiter(waiters []*writeLockWaiter, target *writeLockWaiter) []*writeLockWaiter {
	for i, waiter := range waiters {
		if waiter == target {
			copy(waiters[i:], waiters[i+1:])
			waiters[len(waiters)-1] = nil
			return waiters[:len(waiters)-1]
		}
	}
	return waiters
}
