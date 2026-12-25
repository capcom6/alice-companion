package tools

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/capcom6/alice-companion/internal/iot"
	"github.com/capcom6/alice-companion/internal/llm"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// doneBrightnessPayload is a fixed DONE action response for one brightness
// step, so the report path can run without a real adapter.
const doneBrightnessPayload = `{"status":"ok","request_id":"req-bright","devices":[{"id":"lamp-kitchen",` +
	`"capabilities":[{"type":"devices.capabilities.range",` +
	`"state":{"instance":"brightness","action_result":{"status":"DONE"}}}]}]}`

// countingTransport records every platform request and fails it: mechanics
// tests must prove zero platform traffic instead of reaching the adapter.
type countingTransport struct {
	mu    sync.Mutex
	calls int
}

func (c *countingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	c.mu.Lock()
	c.calls++
	c.mu.Unlock()

	return nil, errors.New("unexpected platform call")
}

func (c *countingTransport) arrivals() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.calls
}

// doneTransport serves the fixed DONE action response for any platform
// call, so the D9-B report path can be exercised end to end.
type doneTransport struct{}

func (doneTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Status:     "200 OK",
		Body:       io.NopCloser(strings.NewReader(doneBrightnessPayload)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
	}, nil
}

// newTestService builds a tools service over an IoT service whose transport
// records and fails any platform call.
func newTestService(t *testing.T) (*Service, *countingTransport) {
	t.Helper()

	transport := &countingTransport{}
	iotService := iot.NewService(
		iot.Config{Token: "", Timeout: time.Second},
		&http.Client{Transport: transport},
		iot.NewMetrics(prometheus.NewRegistry()),
		zap.NewNop(),
	)

	return NewService(iotService, zap.NewNop()), transport
}

// TestSchemaIsPrecomputedAndByteStable pins the D13 schema contract: every
// Schema call serves the same precomputed slice with identical content, so
// the request prefix stays cacheable (wire-level byte equality of the tool
// JSON is pinned by the chat prompt-tail test).
func TestSchemaIsPrecomputedAndByteStable(t *testing.T) {
	t.Parallel()

	svc, _ := newTestService(t)

	first := svc.Schema()
	second := svc.Schema()
	require.Len(t, first, 1)
	require.Len(t, second, 1)

	assert.Same(t, &first[0], &second[0], "Schema must serve the precomputed slice")
	assert.Equal(t, first, second, "the tool list must be stable across Schema calls")
	assert.Equal(t, controlDeviceName, first[0].Name)
}

// TestExecuteExpiredRunCtxDegradesBeforeAnyPlatformCall pins the expiry
// boundary: an expired run context degrades to ("", true) before any step
// is recorded and never reaches the platform, even when the call itself
// would resolve.
func TestExecuteExpiredRunCtxDegradesBeforeAnyPlatformCall(t *testing.T) {
	t.Parallel()

	svc, transport := newTestService(t)
	runCtx, cancel := context.WithCancel(context.Background())
	cancel()

	snapshot := iot.Snapshot{
		Devices: []iot.Device{{ID: "lamp-kitchen", Name: "Кухонный свет"}},
	}
	calls := []llm.ToolCall{{
		ID:        "call-1",
		Name:      controlDeviceName,
		Arguments: `{"device":"Кухонный свет","action":"turn_on"}`,
	}}

	report, degraded := svc.Execute(runCtx, snapshot, calls)

	assert.True(t, degraded)
	assert.Empty(t, report)
	assert.Zero(t, transport.arrivals(), "an expired run context must not reach the platform")
}

// TestExecuteReportSpeaksFractionalBrightnessWithoutTruncation pins the
// owner-approved number rendering on the D9-B report path: a set_brightness
// value of 50.7 reaches the platform as 50.7 and is spoken as "яркость
// 50,7" (Russian decimal comma), never truncated to "яркость 50".
func TestExecuteReportSpeaksFractionalBrightnessWithoutTruncation(t *testing.T) {
	t.Parallel()

	iotService := iot.NewService(
		iot.Config{Token: "", Timeout: time.Second},
		&http.Client{Transport: doneTransport{}},
		iot.NewMetrics(prometheus.NewRegistry()),
		zap.NewNop(),
	)
	svc := NewService(iotService, zap.NewNop())

	snapshot := iot.Snapshot{
		Devices: []iot.Device{{ID: "lamp-kitchen", Name: "Кухонный свет"}},
	}
	calls := []llm.ToolCall{{
		ID:        "call-1",
		Name:      controlDeviceName,
		Arguments: `{"device":"Кухонный свет","action":"set_brightness","value":50.7}`,
	}}

	report, degraded := svc.Execute(context.Background(), snapshot, calls)

	require.False(t, degraded)
	assert.Equal(t, "Готово: Кухонный свет - яркость 50,7.", report)
	assert.Contains(t, report, "яркость 50,7")
	assert.NotContains(t, report, "яркость 50.",
		"a fractional brightness must not be truncated to an integer")
}

// TestExecuteReportKeepsIntegerBrightnessByteIdentical pins the freeze: an
// integer set_brightness value keeps the exact pre-fix report wording.
func TestExecuteReportKeepsIntegerBrightnessByteIdentical(t *testing.T) {
	t.Parallel()

	iotService := iot.NewService(
		iot.Config{Token: "", Timeout: time.Second},
		&http.Client{Transport: doneTransport{}},
		iot.NewMetrics(prometheus.NewRegistry()),
		zap.NewNop(),
	)
	svc := NewService(iotService, zap.NewNop())

	snapshot := iot.Snapshot{
		Devices: []iot.Device{{ID: "lamp-kitchen", Name: "Кухонный свет"}},
	}
	calls := []llm.ToolCall{{
		ID:        "call-1",
		Name:      controlDeviceName,
		Arguments: `{"device":"Кухонный свет","action":"set_brightness","value":80}`,
	}}

	report, degraded := svc.Execute(context.Background(), snapshot, calls)

	require.False(t, degraded)
	assert.Equal(t, "Готово: Кухонный свет - яркость 80.", report)
}
