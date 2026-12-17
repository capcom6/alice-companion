package chat

import "context"

// UserLocks is the test-visible alias of the internal lock table.
type UserLocks = userLocks

// NewUserLocks builds a lock table for the external test package.
func NewUserLocks() *UserLocks {
	return newUserLocks()
}

// Acquire exposes the internal acquire to the external test package.
func (l *UserLocks) Acquire(ctx context.Context, key string) (func(), bool) {
	return l.acquire(ctx, key)
}

// EntryCount reports how many keys currently hold an entry.
func (l *UserLocks) EntryCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()

	return len(l.locks)
}

// Refs reports the reference count for key, or -1 when no entry exists.
func (l *UserLocks) Refs(key string) int {
	l.mu.Lock()
	defer l.mu.Unlock()

	entry, ok := l.locks[key]
	if !ok {
		return -1
	}

	return entry.refs
}
