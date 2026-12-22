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
		NewMetricsWith(prometheus.NewRegistry()),
		zap.NewNop(),
	)
	cache := newSnapshotCache(50 * time.Millisecond)
	ctx := context.Background()

	_, err := cache.get(ctx, client)
	require.NoError(t, err)

	_, err = cache.get(ctx, client)
	require.NoError(t, err)
	require.Equal(t, int32(1), transport.calls.Load(), "a fresh snapshot must be served from cache")

	time.Sleep(100 * time.Millisecond)

	_, err = cache.get(ctx, client)
	require.NoError(t, err)
	assert.Equal(t, int32(2), transport.calls.Load(), "an expired snapshot must be refetched")
}
