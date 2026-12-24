package llm_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/capcom6/alice-companion/internal/llm"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

const completionPayload = `{"id":"x","object":"chat.completion","created":0,"model":"m",` +
	`"choices":[{"index":0,"message":{"role":"assistant","content":"Привет! Чем помочь?"},` +
	`"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`

// newService builds the module entry point under test. The former llm.Client
// merged into llm.Service (decision D15/C3): the SDK client is constructed
// internally from the injected HTTP client, so transport injection flows
// through httpClient exactly as before.
func newService(config llm.Config, httpClient *http.Client, metrics *llm.Metrics, logger *zap.Logger) *llm.Service {
	return llm.NewService(config, httpClient, metrics, logger)
}

func TestClientCompletesThroughInjectedHTTPClient(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(completionPayload))
	}))
	t.Cleanup(srv.Close)

	metrics := llm.NewMetrics(prometheus.NewRegistry())
	config := llm.Config{
		BaseURL:   srv.URL + "/v1",
		Model:     "m",
		APIKey:    "sk-test-key",
		Timeout:   time.Second,
		MaxTokens: 64,
	}
	client := newService(config, srv.Client(), metrics, zap.NewNop())

	answer, err := client.Complete(context.Background(), []llm.Message{
		{Role: "user", Content: "привет"},
	})
	require.NoError(t, err)
	assert.Equal(t, "Привет! Чем помочь?", answer)
	assert.InDelta(t, 1.0, testutil.ToFloat64(metrics.Requests), 0.001)
}

func TestClientForcedOutageRedactsKeyAtDebugLevel(t *testing.T) {
	t.Parallel()

	const secret = "sk-secret-must-never-leak"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"message":"upstream failure ` + secret + `"}}`))
	}))
	t.Cleanup(srv.Close)

	core, logs := observer.New(zapcore.DebugLevel)
	metrics := llm.NewMetrics(prometheus.NewRegistry())
	config := llm.Config{
		BaseURL:   srv.URL + "/v1",
		Model:     "m",
		APIKey:    secret,
		Timeout:   time.Second,
		MaxTokens: 64,
	}
	client := newService(config, srv.Client(), metrics, zap.New(core))

	_, err := client.Complete(context.Background(), []llm.Message{
		{Role: "user", Content: "привет"},
	})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), secret)
	assert.InDelta(t, 1.0, testutil.ToFloat64(metrics.Requests), 0.001)

	entries := logs.All()
	require.NotEmpty(t, entries, "debug log must be emitted on outage")
	for _, entry := range entries {
		assert.NotContains(t, entry.Message, secret)
		for _, field := range entry.Context {
			assert.NotContains(t, field.String, secret)
		}
	}
}

func TestClientNullCompletionIsUnavailable(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("null"))
	}))
	t.Cleanup(srv.Close)

	metrics := llm.NewMetrics(prometheus.NewRegistry())
	config := llm.Config{
		BaseURL:   srv.URL + "/v1",
		Model:     "m",
		APIKey:    "sk-test-key",
		Timeout:   time.Second,
		MaxTokens: 64,
	}
	client := newService(config, srv.Client(), metrics, zap.NewNop())

	_, err := client.Complete(context.Background(), []llm.Message{
		{Role: "user", Content: "привет"},
	})
	require.ErrorIs(t, err, llm.ErrUnavailable)
	assert.InDelta(t, 1.0, testutil.ToFloat64(metrics.Requests), 0.001)
}

// TestClientWithoutKeyIsUnavailableImmediately pins tokenless boot: an empty
// API key must not construct an SDK client inside NewService, so the call
// fails fast into the fallback path with the request counter still counted.
func TestClientWithoutKeyIsUnavailableImmediately(t *testing.T) {
	t.Parallel()

	config := llm.Config{Timeout: time.Second}
	metrics := llm.NewMetrics(prometheus.NewRegistry())

	client := newService(config, &http.Client{}, metrics, zap.NewNop())
	_, err := client.Complete(context.Background(), []llm.Message{
		{Role: "user", Content: "привет"},
	})
	require.ErrorIs(t, err, llm.ErrUnavailable)
	assert.InDelta(t, 1.0, testutil.ToFloat64(metrics.Requests), 0.001)
}

func TestClientHonorsTimeout(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(200 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(completionPayload))
	}))
	t.Cleanup(srv.Close)

	metrics := llm.NewMetrics(prometheus.NewRegistry())
	config := llm.Config{
		BaseURL:   srv.URL + "/v1",
		Model:     "m",
		APIKey:    "sk-test-key",
		Timeout:   20 * time.Millisecond,
		MaxTokens: 64,
	}
	client := newService(config, srv.Client(), metrics, zap.NewNop())

	started := time.Now()
	_, err := client.Complete(context.Background(), []llm.Message{
		{Role: "user", Content: "привет"},
	})
	elapsed := time.Since(started)

	require.Error(t, err)
	assert.Less(t, elapsed, time.Second)
}

// TestMetricsExposeRequestCounter pins the module-owned request counter. The
// fallback counter moved to the chat module (owner rule D12) and is asserted
// there under its unchanged FQName.
func TestMetricsExposeRequestCounter(t *testing.T) {
	t.Parallel()

	reg := prometheus.NewRegistry()
	metrics := llm.NewMetrics(reg)
	metrics.IncRequest()

	families, err := reg.Gather()
	require.NoError(t, err)

	names := make([]string, 0, len(families))
	for _, family := range families {
		names = append(names, family.GetName())
	}
	assert.Contains(t, names, "alice_llm_requests_total")
	assert.NotContains(t, names, "alice_llm_fallback_total",
		"the fallback counter must no longer be registered by the llm module")
}
