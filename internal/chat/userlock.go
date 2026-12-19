package chat

import (
	"context"
	"sync"
)

// userLock is one dialog key's semaphore plus the number of acquirers that
// currently hold or wait on it.
type userLock struct {
	sem  chan struct{}
	refs int
}

// userLocks serializes work on one dialog key. An entry is created on first
// use and deleted when its reference count reaches zero, so idle users do not
// accumulate entries while waiters keep sharing one semaphore.
type userLocks struct {
	mu    sync.Mutex
	locks map[string]*userLock
}

func newUserLocks() *userLocks {
	return &userLocks{mu: sync.Mutex{}, locks: make(map[string]*userLock)}
}

// acquire waits for the key's turn slot, or reports false when ctx is done.
// The returned function releases the slot and must be called exactly once.
func (l *userLocks) acquire(ctx context.Context, key string) (func(), bool) {
	l.mu.Lock()
	entry, ok := l.locks[key]
	if !ok {
		entry = &userLock{sem: make(chan struct{}, 1), refs: 0}
		l.locks[key] = entry
	}
	entry.refs++
	l.mu.Unlock()

	select {
	case entry.sem <- struct{}{}:
		return func() {
			<-entry.sem
			l.release(key, entry)
		}, true
	case <-ctx.Done():
		l.release(key, entry)

		return nil, false
	}
}

// release drops one acquirer and removes the key when no holder or waiter
// remains, so a later acquirer starts a fresh semaphore.
func (l *userLocks) release(key string, entry *userLock) {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry.refs--
	if entry.refs == 0 && l.locks[key] == entry {
		delete(l.locks, key)
	}
}
