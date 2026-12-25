package iot

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

const inPackageSnapshotPayload = `{"status":"ok","request_id":"req-in-package","devices":[],"scenarios":[]}`

// countingSnapshotTransport serves one snapshot payload and counts calls.
type countingSnapshotTransport struct {
	calls atomic.Int32
}

func (tr *countingSnapshotTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	tr.calls.Add(1)

	return &http.Response{
		StatusCode: http.StatusOK,
		Status:     "200 OK",
		Body:       io.NopCloser(strings.NewReader(inPackageSnapshotPayload)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Request:    req,
	}, nil
}

// TestSnapshotCacheRefreshesAfterTTL pins the cache TTL mechanics from inside
// the package: a fresh cache serves from memory, an expired one refetches.
// The TTL is an instance field, so the test builds the cache with a near-zero
// value instead of reaching through any export.
func TestSnapshotCacheRefreshesAfterTTL(t *testing.T) {
	t.Parallel()

	transport := &countingSnapshotTransport{}
	client := NewClient(
		Config{Token: "y0-in-package-cache-test", Timeout: time.Second},
		&http.Client{Transport: transport},
	)
	cache := newSnapshotCache(50 * time.Millisecond)
	ctx := context.Background()

	_, _, err := cache.get(ctx, client)
	require.NoError(t, err)

	_, _, err = cache.get(ctx, client)
	require.NoError(t, err)
	require.Equal(t, int32(1), transport.calls.Load(), "a fresh snapshot must be served from cache")

	time.Sleep(100 * time.Millisecond)

	_, _, err = cache.get(ctx, client)
	require.NoError(t, err)
	assert.Equal(t, int32(2), transport.calls.Load(), "an expired snapshot must be refetched")
}

// TestUnderLimitSnapshotByteIdentical pins the under-limit contract through
// the Service with a fake transport (the factory-installed limiter is absent
// at this layer): the snapshot decodes exactly as before. Oversized-body
// behavior is proved by httpfx's own limit tests, not here - a faithful
// Factory double is impossible with opaque options.
func TestUnderLimitSnapshotByteIdentical(t *testing.T) {
	t.Parallel()

	service := NewService(
		Config{Token: "y0-under-limit-test", Timeout: time.Second},
		&http.Client{Transport: &countingSnapshotTransport{}},
		NewMetrics(prometheus.NewRegistry()),
		zap.NewNop(),
	)

	snapshot, err := service.Snapshot(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "ok", snapshot.Status)
	assert.Equal(t, "req-in-package", snapshot.RequestID)
	assert.Empty(t, snapshot.Devices)
	assert.Empty(t, snapshot.Scenarios)
}
