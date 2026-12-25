package iot

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// snapshotTTL bounds how long one fetched device snapshot serves prompt
// assembly before the platform is asked again.
const snapshotTTL = 30 * time.Second

// snapshotCache serves a short-TTL copy of the platform device snapshot. It
// lives in the iot service layer because the service layer is the preferred
// place for caches over a wrapped client (owner rule D12). The lock is held
// across the fetch: turns for one user are already serialized by the chat
// user lock and v1 is single-tenant.
type snapshotCache struct {
	mu        sync.Mutex
	ttl       time.Duration
	snapshot  *Snapshot
	fetchedAt time.Time
	valid     bool
}

func newSnapshotCache(ttl time.Duration) *snapshotCache {
	return &snapshotCache{
		mu:        sync.Mutex{},
		ttl:       ttl,
		snapshot:  nil,
		fetchedAt: time.Time{},
		valid:     false,
	}
}

// get returns the cached snapshot while it is fresh, otherwise fetches a new
// one through the client's per-call timeout, passing the fetch's response
// metadata through for the service layer's logging. Fetch failures are never
// cached, so a transient outage only costs the current turn.
func (c *snapshotCache) get(ctx context.Context, client *Client) (Snapshot, callMeta, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.valid && time.Since(c.fetchedAt) < c.ttl {
		return *c.snapshot, callMeta{}, nil
	}

	snapshot, meta, err := client.snapshot(ctx)
	if err != nil {
		return Snapshot{}, meta, fmt.Errorf("fetch snapshot: %w", err)
	}

	c.snapshot = &snapshot
	c.fetchedAt = time.Now()
	c.valid = true

	return snapshot, meta, nil
}
