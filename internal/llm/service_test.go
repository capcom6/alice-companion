package llm_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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
// through httpClient exactly as before. These tests keep the text-only path:
// the tool defs parameter is nil (decision D14, empty group).
func newService(config llm.Config, httpClient *http.Client, metrics *llm.Metrics, logger *zap.Logger) *llm.Service {
	return llm.NewService(config, httpClient, metrics, logger, nil)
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

	completion, err := client.Complete(context.Background(), []llm.Message{
		{Role: "user", Content: "привет"},
	})
	require.NoError(t, err)
	assert.Equal(t, "Привет! Чем помочь?", completion.Content)
	assert.InDelta(t, 1.0, testutil.ToFloat64(metrics.Requests), 0.001)
}

// recordingTransport records the raw body of each completion request and
// answers with the fixed completion payload, so a test can assert the wire
// shape of the tools parameter. RoundTrip runs synchronously on the caller's
// goroutine, so no locking is needed.
type recordingTransport struct {
	body []byte
}

func (rt *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	rt.body = body

	return &http.Response{
		StatusCode: http.StatusOK,
		Status:     "200 OK",
		Body:       io.NopCloser(strings.NewReader(completionPayload)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Request:    req,
	}, nil
}

// TestCompleteAttachesStoredToolDefs pins decision D14: the service stores
// the tool definitions handed to NewService and offers them on every
// Complete request, while an empty list keeps the text-only path with no
// tools parameter on the wire.
func TestCompleteAttachesStoredToolDefs(t *testing.T) {
	t.Parallel()

	config := llm.Config{
		BaseURL:   "http://llm.test/v1",
		Model:     "test-model",
		APIKey:    "sk-test-key",
		Timeout:   time.Second,
		MaxTokens: 64,
	}
	messages := []llm.Message{{Role: "user", Content: "привет"}}

	withTools := &recordingTransport{}
	stored := llm.NewService(
		config,
		&http.Client{Transport: withTools},
		llm.NewMetrics(prometheus.NewRegistry()),
		zap.NewNop(),
		[]llm.Tool{{
			Name:        "control_device",
			Description: "test tool",
			Parameters:  map[string]any{"type": "object"},
		}},
	)

	completion, err := stored.Complete(context.Background(), messages)
	require.NoError(t, err)
	assert.Equal(t, "Привет! Чем помочь?", completion.Content)

	var offered struct {
		Tools []map[string]any `json:"tools"`
	}
	require.NoError(t, json.Unmarshal(withTools.body, &offered))
	require.Len(t, offered.Tools, 1)
	function, ok := offered.Tools[0]["function"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "control_device", function["name"])

	plainTransport := &recordingTransport{}
	plain := llm.NewService(
		config,
		&http.Client{Transport: plainTransport},
		llm.NewMetrics(prometheus.NewRegistry()),
		zap.NewNop(),
		nil,
	)

	_, err = plain.Complete(context.Background(), messages)
	require.NoError(t, err)
	assert.NotContains(t, string(plainTransport.body), `"tools"`,
		"an empty defs list must stay text-only on the wire")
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

const whitespaceOnlyPayload = `{"id":"x","object":"chat.completion","created":0,"model":"m",` +
	`"choices":[{"index":0,"message":{"role":"assistant","content":" \n "},"finish_reason":"stop"}],` +
	`"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`

const whitespaceToolCallPayload = `{"id":"x","object":"chat.completion","created":0,"model":"m",` +
	`"choices":[{"index":0,"message":{"role":"assistant","content":" \n ","tool_calls":[` +
	`{"id":"call_1","type":"function","function":{"name":"control_device","arguments":"{}"}}]},` +
	`"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`

// TestCompleteRejectsWhitespaceOnlyContent pins the fix (CodeRabbit thread
// 5027860255): a whitespace-only answer with no tool calls is unavailable,
// with the request counter and Debug log behavior unchanged.
func TestCompleteRejectsWhitespaceOnlyContent(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(whitespaceOnlyPayload))
	}))
	t.Cleanup(srv.Close)

	core, logs := observer.New(zapcore.DebugLevel)
	metrics := llm.NewMetrics(prometheus.NewRegistry())
	config := llm.Config{
		BaseURL:   srv.URL + "/v1",
		Model:     "m",
		APIKey:    "sk-test-key",
		Timeout:   time.Second,
		MaxTokens: 64,
	}
	client := newService(config, srv.Client(), metrics, zap.New(core))

	_, err := client.Complete(context.Background(), []llm.Message{
		{Role: "user", Content: "привет"},
	})
	require.ErrorIs(t, err, llm.ErrUnavailable)
	assert.InDelta(t, 1.0, testutil.ToFloat64(metrics.Requests), 0.001)
	assert.NotEmpty(t, logs.All(), "debug log must be emitted for an unavailable answer")
}

// TestCompleteKeepsToolOnlyAnswerWithWhitespaceContent pins the
// zero-tool-call half of the condition: whitespace content alongside a valid
// tool call still succeeds and the tool call survives.
func TestCompleteKeepsToolOnlyAnswerWithWhitespaceContent(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(whitespaceToolCallPayload))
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

	completion, err := client.Complete(context.Background(), []llm.Message{
		{Role: "user", Content: "привет"},
	})
	require.NoError(t, err)
	assert.Equal(t, " \n ", completion.Content)
	require.Len(t, completion.ToolCalls, 1)
	assert.Equal(t, "control_device", completion.ToolCalls[0].Name)
	assert.InDelta(t, 1.0, testutil.ToFloat64(metrics.Requests), 0.001)
}
