package iot_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/capcom6/alice-companion/internal/iot"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// tokenEchoTransport fails every request with an error whose text echoes the
// bearer token, simulating a transport that leaks request material.
type tokenEchoTransport struct{}

func (tokenEchoTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, fmt.Errorf("dial tcp 127.0.0.1:443: Authorization: Bearer %s", testToken)
}

// TestTransportErrorNeverCarriesToken pins the transport-error redaction AC:
// the returned error is anchored on a sentinel with only redacted detail, and
// no log message or field may contain the token.
func TestTransportErrorNeverCarriesToken(t *testing.T) {
	t.Parallel()

	core, logs := observer.New(zapcore.DebugLevel)
	metrics := iot.NewMetricsWith(prometheus.NewRegistry())
	client := iot.NewClient(
		iot.Config{Token: testToken, Timeout: time.Second},
		&http.Client{Transport: tokenEchoTransport{}},
		metrics,
		zap.New(core),
	)

	_, err := client.Snapshot(context.Background())
	require.Error(t, err)
	assert.NotContains(t, err.Error(), testToken)
	require.ErrorIs(t, err, iot.ErrRequestFailed)
	assert.Contains(t, err.Error(), "[REDACTED]", "the redacted detail must survive the wrap")

	entries := logs.All()
	require.NotEmpty(t, entries, "transport failures must be logged for incidents")
	for _, entry := range entries {
		assert.NotContains(t, entry.Message, testToken)
		for _, field := range entry.Context {
			assert.NotContains(t, field.String, testToken)
		}
	}
}

// TestRunScenarioRejectsNonOKBody pins the scenario status check: a 2xx body
// reporting anything other than status ok is ErrRequestFailed.
func TestRunScenarioRejectsNonOKBody(t *testing.T) {
	t.Parallel()

	srv, captured := captureHandler(t, `{"request_id": "req-sc-err", "status": "error"}`)
	metrics := iot.NewMetricsWith(prometheus.NewRegistry())
	client := newClient(t, srv, iot.Config{Token: testToken, Timeout: time.Second}, metrics, zap.NewNop())

	err := client.RunScenario(context.Background(), "sc-1")
	require.ErrorIs(t, err, iot.ErrRequestFailed)
	assert.NotContains(t, err.Error(), testToken)

	request := <-captured
	assert.Equal(t, http.MethodPost, request.method)
	assert.Equal(t, "/v1.0/scenarios/sc-1/actions", request.path)
	assert.InDelta(t, 1.0, testutil.ToFloat64(metrics.Actions), 0.001)
}
