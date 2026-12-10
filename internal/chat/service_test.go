package chat_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/capcom6/alice-companion/internal/alice"
	"github.com/capcom6/alice-companion/internal/chat"
	"github.com/capcom6/alice-companion/internal/llm"
	"github.com/capcom6/alice-companion/internal/tts"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

const completionPayloadFmt = `{"id":"x","object":"chat.completion","created":0,"model":"m",` +
	`"choices":[{"index":0,"message":{"role":"assistant","content":%q},` +
	`"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`

const (
	testServiceDeadline = 2800 * time.Millisecond
	testPersonaName     = "Алиса"
)

func countSentences(s string) int {
	count := 0
	for _, r := range s {
		switch r {
		case '.', '!', '?', '…':
			count++
		}
	}

	return count
}

func newSDK(config llm.Config, httpClient *http.Client) *openai.Client {
	sdk := openai.NewClient(
		option.WithAPIKey(config.APIKey),
		option.WithBaseURL(config.BaseURL),
		option.WithHTTPClient(httpClient),
	)

	return &sdk
}

type promptTurn struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type promptBody struct {
	Messages []promptTurn `json:"messages"`
}

// fakeLLMTransport is a controllable HTTP transport for the real llm.Client.
type fakeLLMTransport struct {
	mu      sync.Mutex
	answer  string
	status  int
	block   bool
	calls   int
	prompts [][]promptTurn
}

func newFakeLLMTransport(answer string) *fakeLLMTransport {
	return &fakeLLMTransport{answer: answer, status: http.StatusOK}
}

func newOutageTransport() *fakeLLMTransport {
	return &fakeLLMTransport{status: http.StatusInternalServerError}
}

func newBlockingTransport() *fakeLLMTransport {
	return &fakeLLMTransport{status: http.StatusOK, block: true}
}

func (tr *fakeLLMTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	tr.mu.Lock()
	tr.calls++
	if req.Body != nil {
		body, err := io.ReadAll(req.Body)
		if err == nil {
			var parsed promptBody
			if jsonErr := json.Unmarshal(body, &parsed); jsonErr == nil {
				tr.prompts = append(tr.prompts, parsed.Messages)
			}
		}
	}
	answer, status, block := tr.answer, tr.status, tr.block
	tr.mu.Unlock()

	if block {
		<-req.Context().Done()

		return nil, req.Context().Err()
	}

	payload := fmt.Sprintf(completionPayloadFmt, answer)
	if status != http.StatusOK {
		payload = `{"error":{"message":"upstream outage"}}`
	}

	return &http.Response{
		StatusCode: status,
		Status:     strconv.Itoa(status) + " " + http.StatusText(status),
		Body:       io.NopCloser(strings.NewReader(payload)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Request:    req,
	}, nil
}

func (tr *fakeLLMTransport) state() (int, [][]promptTurn) {
	tr.mu.Lock()
	defer tr.mu.Unlock()

	prompts := make([][]promptTurn, len(tr.prompts))
	for i, turns := range tr.prompts {
		prompts[i] = append([]promptTurn(nil), turns...)
	}

	return tr.calls, prompts
}

func testChatConfig(deadline time.Duration) chat.Config {
	return chat.Config{
		Deadline: deadline,
		Name:     testPersonaName,
		Prompt:   "",
	}
}

func newService(
	t *testing.T,
	transport http.RoundTripper,
	cfg chat.Config,
) (*chat.Service, *llm.Metrics) {
	t.Helper()

	metrics := llm.NewMetricsWith(prometheus.NewRegistry())
	config := llm.Config{
		BaseURL:   "http://llm.test/v1",
		Model:     "test-model",
		APIKey:    "sk-test-key",
		Timeout:   2500 * time.Millisecond,
		MaxTokens: 64,
	}
	sdk := newSDK(config, &http.Client{Transport: transport})
	require.NotNil(t, sdk)

	svc := chat.New(
		cfg,
		llm.NewClient(config, sdk, metrics, zap.NewNop()),
		metrics,
		chat.NewDialogStore(),
		zap.NewNop(),
	)

	return svc, metrics
}

func authorizedTurn(utterance string) alice.WebhookRequest {
	return alice.WebhookRequest{
		Session: alice.Session{
			MessageID: 2,
			SessionID: "session-1",
			User:      &alice.User{UserID: "user-1"},
			New:       false,
		},
		Request: alice.Utterance{
			Command:           utterance,
			OriginalUtterance: utterance,
			Type:              "SimpleUtterance",
		},
		Version: alice.ProtocolVersion,
	}
}

var personaProbes = []struct {
	name       string
	utterance  string
	canned     string
	wantMarkup []string
}{
	{
		name:       "greeting-in-persona",
		utterance:  "привет",
		canned:     "Привет! Я Алиса. Чем могу помочь?",
		wantMarkup: []string{"+"},
	},
	{
		name:       "status-in-persona",
		utterance:  "как дела",
		canned:     "Хорошо, спасибо! Алиса на связи.",
		wantMarkup: []string{"sil <[200]>"},
	},
	{
		name:       "help-in-persona",
		utterance:  "что ты умеешь",
		canned:     "Я могу поболтать и отвечать на вопросы. Чем помочь?",
		wantMarkup: nil,
	},
}

func TestServicePersonaProbeTable(t *testing.T) {
	t.Parallel()

	for _, probe := range personaProbes {
		transport := newFakeLLMTransport(probe.canned)
		svc, metrics := newService(t, transport, testChatConfig(testServiceDeadline))
		req := authorizedTurn(probe.utterance)

		resp := svc.Reply(context.Background(), &req)
		text, shaped := resp.Response.Text, resp.Response.TTS

		require.NotEmpty(t, text, probe.name)
		require.NotEmpty(t, shaped, probe.name)
		assert.LessOrEqual(t, countSentences(text), tts.MaxSentences, probe.name)
		assert.NotContains(t, shaped, "<speak", probe.name)
		for _, markup := range probe.wantMarkup {
			assert.Contains(t, shaped, markup, probe.name)
		}
		assert.InDelta(t, 1.0, testutil.ToFloat64(metrics.Requests), 0.001, probe.name)
		assert.Zero(t, testutil.ToFloat64(metrics.Fallbacks), probe.name)

		_, prompts := transport.state()
		require.NotEmpty(t, prompts, probe.name)
		require.NotEmpty(t, prompts[0], probe.name)
		assert.Equal(t, "system", prompts[0][0].Role, probe.name)
		assert.Contains(t, prompts[0][0].Content, "Алиса", probe.name)
		assert.Contains(t, prompts[0][0].Content, "коротко", probe.name)
		assert.Equal(t, probe.utterance, prompts[0][len(prompts[0])-1].Content, probe.name)
	}
}

func TestServiceDefaultPersonaIsByteIdentical(t *testing.T) {
	t.Parallel()

	const legacyPersona = "Ты Алиса, дружелюбный голосовой помощник. " +
		"Отвечай по-русски, коротко и простыми предложениями (не больше трёх). " +
		"Не используй Markdown, обычный SSML или технические термины. " +
		"Если не знаешь ответ, честно скажи об этом."

	transport := newFakeLLMTransport("Коротко.")
	svc, _ := newService(t, transport, testChatConfig(testServiceDeadline))
	req := authorizedTurn("привет")

	_ = svc.Reply(context.Background(), &req)

	_, prompts := transport.state()
	require.NotEmpty(t, prompts)
	require.NotEmpty(t, prompts[0])
	assert.Equal(t, legacyPersona, prompts[0][0].Content)
}

func TestServicePersonaPromptOverride(t *testing.T) {
	t.Parallel()

	transport := newFakeLLMTransport("Коротко.")
	cfg := testChatConfig(testServiceDeadline)
	cfg.Prompt = "Только свой системный текст."
	svc, _ := newService(t, transport, cfg)
	req := authorizedTurn("привет")

	_ = svc.Reply(context.Background(), &req)

	_, prompts := transport.state()
	require.NotEmpty(t, prompts)
	require.NotEmpty(t, prompts[0])
	assert.Equal(t, "Только свой системный текст.", prompts[0][0].Content)
	assert.NotContains(t, prompts[0][0].Content, testPersonaName)
}

func TestServiceNewSessionGreetsWithoutLLM(t *testing.T) {
	t.Parallel()

	transport := newFakeLLMTransport("must not be used")
	svc, metrics := newService(t, transport, testChatConfig(testServiceDeadline))
	req := authorizedTurn("привет")
	req.Session.New = true

	resp := svc.Reply(context.Background(), &req)

	assert.Contains(t, resp.Response.Text, "Здравствуйте")
	assert.NotContains(t, resp.Response.TTS, "<")
	calls, _ := transport.state()
	assert.Zero(t, calls)
	assert.Zero(t, testutil.ToFloat64(metrics.Requests))
}

func TestServiceFallbackOnLLMError(t *testing.T) {
	t.Parallel()

	svc, metrics := newService(t, newOutageTransport(), testChatConfig(50*time.Millisecond))
	req := authorizedTurn("open the door")

	resp := svc.Reply(context.Background(), &req)

	assert.Equal(t, "Вы сказали: open the door", resp.Response.Text)
	assert.Equal(t, "Вы сказали: open the door", resp.Response.TTS)
	assert.InDelta(t, 1.0, testutil.ToFloat64(metrics.Fallbacks), 0.001)
	assert.InDelta(t, 1.0, testutil.ToFloat64(metrics.Requests), 0.001)
}

func TestServiceFallbackOnDeadline(t *testing.T) {
	t.Parallel()

	svc, metrics := newService(t, newBlockingTransport(), testChatConfig(20*time.Millisecond))
	req := authorizedTurn("are you there")

	started := time.Now()
	resp := svc.Reply(context.Background(), &req)
	elapsed := time.Since(started)

	assert.Equal(t, "Вы сказали: are you there", resp.Response.Text)
	assert.Less(t, elapsed, 500*time.Millisecond)
	assert.InDelta(t, 1.0, testutil.ToFloat64(metrics.Fallbacks), 0.001)
}

func TestServiceAnonymousNeverCallsLLM(t *testing.T) {
	t.Parallel()

	transport := newFakeLLMTransport("must not be used")
	svc, metrics := newService(t, transport, testChatConfig(testServiceDeadline))
	req := authorizedTurn("hello there")
	req.Session.User = nil

	resp := svc.Reply(context.Background(), &req)

	assert.Equal(t, "Вы сказали: hello there", resp.Response.Text)
	calls, _ := transport.state()
	assert.Zero(t, calls)
	assert.Zero(t, testutil.ToFloat64(metrics.Requests))
	assert.Zero(t, testutil.ToFloat64(metrics.Fallbacks))
}

func TestServiceHistoryStaysBounded(t *testing.T) {
	t.Parallel()

	transport := newFakeLLMTransport("Коротко. Я здесь.")
	svc, _ := newService(t, transport, testChatConfig(testServiceDeadline))

	for range chat.MaxDialogTurns * 2 {
		req := authorizedTurn("сообщение")
		_ = svc.Reply(context.Background(), &req)
	}

	_, prompts := transport.state()
	require.NotEmpty(t, prompts)
	assert.LessOrEqual(t, len(prompts[len(prompts)-1]), 2*chat.MaxDialogTurns+2)
}
