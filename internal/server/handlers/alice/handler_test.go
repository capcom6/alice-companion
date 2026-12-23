package alice_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/capcom6/alice-companion/internal/alice"
	"github.com/capcom6/alice-companion/internal/chat"
	"github.com/capcom6/alice-companion/internal/db/migrations"
	"github.com/capcom6/alice-companion/internal/iot"
	"github.com/capcom6/alice-companion/internal/llm"
	"github.com/capcom6/alice-companion/internal/memory"
	"github.com/capcom6/alice-companion/internal/server/auth"
	alicehttp "github.com/capcom6/alice-companion/internal/server/handlers/alice"
	"github.com/capcom6/alice-companion/internal/tools"
	"github.com/go-core-fx/fiberfx"
	"github.com/go-core-fx/fiberfx/validation"
	"github.com/go-core-fx/goosefx"
	"github.com/go-core-fx/sqlfx"
	"github.com/go-playground/validator/v10"
	"github.com/gofiber/fiber/v3"
	"github.com/pressly/goose/v3/database"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/sqlitedialect"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	_ "modernc.org/sqlite" // required: registers the pure-Go "sqlite" database/sql driver
)

const testSecret = "test-secret"

const testChatDeadline = 2800 * time.Millisecond

const completionPayloadFmt = `{"id":"x","object":"chat.completion","created":0,"model":"m",` +
	`"choices":[{"index":0,"message":{"role":"assistant","content":%q},` +
	`"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`

// unexpectedIOTTransport fails any platform call: these route tests never
// exercise the IoT join.
type unexpectedIOTTransport struct{}

func (unexpectedIOTTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("unexpected iot call")
}

type fakeCompletionTransport struct {
	answer string
	status int
	block  bool
	calls  atomic.Int32
}

func newFakeCompletionTransport(answer string) *fakeCompletionTransport {
	return &fakeCompletionTransport{answer: answer, status: http.StatusOK}
}

func newOutageTransport() *fakeCompletionTransport {
	return &fakeCompletionTransport{status: http.StatusInternalServerError}
}

// newBlockingCompletionTransport hangs every completion until the request
// context ends, so the deadline chain - not an instant failure - is what
// produces the fallback.
func newBlockingCompletionTransport() *fakeCompletionTransport {
	return &fakeCompletionTransport{status: http.StatusOK, block: true}
}

func (tr *fakeCompletionTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	tr.calls.Add(1)

	if tr.block {
		<-req.Context().Done()

		return nil, req.Context().Err()
	}

	payload := fmt.Sprintf(completionPayloadFmt, tr.answer)
	status := tr.status
	if status != http.StatusOK {
		payload = `{"error":{"message":"forced outage"}}`
	}

	return &http.Response{
		StatusCode: status,
		Status:     strconv.Itoa(status) + " " + http.StatusText(status),
		Body:       io.NopCloser(strings.NewReader(payload)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Request:    req,
	}, nil
}

// counterValue reads one counter's value from a registry by exact metric
// name. The llm request counter lives inside the llm service, so these route
// tests observe it through the registry the service was built with.
func counterValue(t *testing.T, gatherer prometheus.Gatherer, name string) float64 {
	t.Helper()

	families, err := gatherer.Gather()
	require.NoError(t, err)
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
		metrics := family.GetMetric()
		require.Len(t, metrics, 1, name)
		require.NotNil(t, metrics[0].GetCounter(), name)

		return metrics[0].GetCounter().GetValue()
	}

	return 0
}

// newMemoryService builds a memory service over a migrated in-memory SQLite
// database through the same sqlfx path as production.
func newMemoryService(t *testing.T) *memory.Service {
	t.Helper()

	sqlDB, err := sqlfx.New(sqlfx.Config{
		URL:             "sqlite://:memory:",
		ConnMaxIdleTime: 0,
		ConnMaxLifetime: 0,
		MaxOpenConns:    1,
		MaxIdleConns:    1,
	})
	require.NoError(t, err)

	provider, err := goosefx.NewProvider(sqlDB, goosefx.Storage(migrations.FS), database.DialectSQLite3)
	require.NoError(t, err)
	_, err = provider.Up(context.Background())
	require.NoError(t, err)

	bunDB := bun.NewDB(sqlDB, sqlitedialect.New())
	t.Cleanup(func() { _ = bunDB.Close() })

	return memory.New(memory.NewRepository(bunDB), memory.NewMetricsWith(prometheus.NewRegistry()))
}

func newRealChat(t *testing.T, transport http.RoundTripper) (*chat.Service, *prometheus.Registry) {
	t.Helper()

	reg := prometheus.NewRegistry()
	config := llm.Config{
		BaseURL:   "http://llm.test/v1",
		Model:     "test-model",
		APIKey:    "sk-test-key",
		Timeout:   2500 * time.Millisecond,
		MaxTokens: 64,
	}
	llmService := llm.NewServiceWithRegisterer(reg, config, &http.Client{Transport: transport}, zap.NewNop())

	iotService := iot.NewServiceWithRegisterer(
		reg,
		iot.Config{Token: "", Timeout: time.Second},
		&http.Client{Transport: unexpectedIOTTransport{}},
		zap.NewNop(),
	)

	svc := chat.New(
		chat.Config{Deadline: testChatDeadline, Name: "Алиса", Prompt: "", AllowedUserIDs: ""},
		llmService,
		chat.NewMetricsWith(reg),
		chat.NewDialogStore(),
		newMemoryService(t),
		iotService,
		tools.NewService(iotService, zap.NewNop()),
		zap.NewNop(),
	)

	return svc, reg
}

func newOutageChat(t *testing.T) (*chat.Service, *prometheus.Registry) {
	t.Helper()

	return newRealChat(t, newOutageTransport())
}

func newTestApp(t *testing.T, secret string) *fiber.App {
	t.Helper()

	return newTestAppWithLogger(t, secret, zap.NewNop())
}

func newTestAppWithLogger(t *testing.T, secret string, logger *zap.Logger) *fiber.App {
	t.Helper()
	svc, _ := newOutageChat(t)

	return newTestAppWithChat(t, secret, svc, logger)
}

func newTestAppWithChat(t *testing.T, secret string, chatService *chat.Service, logger *zap.Logger) *fiber.App {
	t.Helper()

	app := fiber.New(fiber.Config{ErrorHandler: fiberfx.NewJSONErrorHandler(logger)})
	// Mirror internal/server/module.go: validation.Middleware maps the
	// decorator's validation.Errors to HTTP 400.
	v1 := app.Group("/api/v1")
	v1.Use(validation.Middleware)
	alicehttp.New(
		alice.Config{SharedSecret: secret},
		chatService,
		validator.New(),
		logger,
	).Register(v1)

	return app
}

func doPost(t *testing.T, app *fiber.App, secret, body string) (int, []byte) {
	t.Helper()

	return doPostPath(t, app, secret, "/api/v1/alice/webhook", body)
}

func doPostPath(t *testing.T, app *fiber.App, secret, path, body string) (int, []byte) {
	t.Helper()

	if secret != "" {
		path += "?" + auth.SecretQuery + "=" + url.QueryEscape(secret)
	}

	req, err := http.NewRequestWithContext(
		context.Background(),
		http.MethodPost,
		path,
		strings.NewReader(body),
	)
	require.NoError(t, err)
	req.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationJSON)

	resp, err := app.Test(req, fiber.TestConfig{Timeout: 5 * time.Second})
	require.NoError(t, err)

	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	return resp.StatusCode, data
}

func marshalRequest(t *testing.T, req alice.WebhookRequest) string {
	t.Helper()

	data, err := json.Marshal(req)
	require.NoError(t, err)

	return string(data)
}

func decodeResponse(t *testing.T, data []byte) alice.Response {
	t.Helper()

	var resp alice.Response
	require.NoError(t, json.Unmarshal(data, &resp))

	return resp
}

func newSessionRequest() alice.WebhookRequest {
	return alice.WebhookRequest{
		Meta: alice.Meta{
			Locale:   "ru-RU",
			Timezone: "Europe/Moscow",
			ClientID: "test-client",
		},
		Session: alice.Session{
			MessageID: 1,
			SessionID: "session-1",
			SkillID:   "skill-1",
			User:      &alice.User{UserID: "user-1"},
			Application: &alice.Application{
				ApplicationID: "app-1",
			},
			New: true,
		},
		Request: alice.Utterance{
			Command:           "",
			OriginalUtterance: "",
			Type:              "SimpleUtterance",
		},
		Version: alice.ProtocolVersion,
	}
}

func repeatRequest(command string) alice.WebhookRequest {
	req := newSessionRequest()
	req.Session.MessageID = 2
	req.Session.New = false
	req.Request.Command = command
	req.Request.OriginalUtterance = command

	return req
}

func TestWebhookRejectsMissingSecret(t *testing.T) {
	t.Parallel()

	app := newTestApp(t, testSecret)
	status, body := doPost(t, app, "", marshalRequest(t, newSessionRequest()))

	assert.Equal(t, fiber.StatusUnauthorized, status)

	var errResp fiberfx.ErrorResponse
	require.NoError(t, json.Unmarshal(body, &errResp))
	assert.Equal(t, "unauthorized", errResp.Message)
	assert.Equal(t, fiber.StatusUnauthorized, errResp.Code)
}

func TestWebhookRejectsInvalidSecret(t *testing.T) {
	t.Parallel()

	app := newTestApp(t, testSecret)
	status, _ := doPost(t, app, "wrong-secret", marshalRequest(t, newSessionRequest()))

	assert.Equal(t, fiber.StatusUnauthorized, status)
}

func TestWebhookRejectsWhenSecretIsNotConfigured(t *testing.T) {
	t.Parallel()

	app := newTestApp(t, "")
	status, _ := doPost(t, app, "", marshalRequest(t, newSessionRequest()))

	assert.Equal(t, fiber.StatusUnauthorized, status)
}

func TestWebhookGreetsNewSession(t *testing.T) {
	t.Parallel()

	app := newTestApp(t, testSecret)
	status, body := doPost(t, app, testSecret, marshalRequest(t, newSessionRequest()))
	require.Equal(t, fiber.StatusOK, status)

	resp := decodeResponse(t, body)
	assert.Equal(t, alice.ProtocolVersion, resp.Version)
	assert.Equal(t, int64(1), resp.Session.MessageID)
	assert.Equal(t, "session-1", resp.Session.SessionID)
	assert.False(t, resp.Response.EndSession)
	assert.Contains(t, resp.Response.Text, "Здравствуйте")
	assert.NotEmpty(t, resp.Response.TTS)
	assert.NotContains(t, resp.Response.TTS, "<")
	assert.LessOrEqual(t, len([]rune(resp.Response.Text)), alice.MaxTextLength)
}

func TestWebhookEchoesRepeatUtterance(t *testing.T) {
	t.Parallel()

	app := newTestApp(t, testSecret)
	status, body := doPost(t, app, testSecret, marshalRequest(t, repeatRequest("open the door")))
	require.Equal(t, fiber.StatusOK, status)

	resp := decodeResponse(t, body)
	assert.Equal(t, alice.ProtocolVersion, resp.Version)
	assert.False(t, resp.Response.EndSession)
	assert.Equal(t, "Вы сказали: open the door", resp.Response.Text)
	assert.Equal(t, "Вы сказали: open the door", resp.Response.TTS)
}

func TestWebhookAnswersAnonymousSession(t *testing.T) {
	t.Parallel()

	app := newTestApp(t, testSecret)

	body := `{
		"session": {"message_id": 7, "session_id": "anonymous-1", "new": false},
		"user_id": "top-level-must-be-ignored",
		"request": {"command": "hello there", "original_utterance": "hello there", "type": "SimpleUtterance"},
		"version": "1.0"
	}`
	status, data := doPost(t, app, testSecret, body)
	require.Equal(t, fiber.StatusOK, status)

	resp := decodeResponse(t, data)
	assert.Equal(t, "Вы сказали: hello there", resp.Response.Text)
}

func TestWebhookGreetsAnonymousNewSession(t *testing.T) {
	t.Parallel()

	app := newTestApp(t, testSecret)

	body := `{
		"session": {"message_id": 8, "session_id": "anonymous-2", "new": true},
		"request": {"command": "", "original_utterance": "", "type": "SimpleUtterance"},
		"version": "1.0"
	}`
	status, data := doPost(t, app, testSecret, body)
	require.Equal(t, fiber.StatusOK, status)

	resp := decodeResponse(t, data)
	assert.Contains(t, resp.Response.Text, "Здравствуйте")
}

func TestWebhookFallsBackToOriginalUtterance(t *testing.T) {
	t.Parallel()

	req := repeatRequest("")
	req.Request.OriginalUtterance = "spoken phrase"

	app := newTestApp(t, testSecret)
	status, body := doPost(t, app, testSecret, marshalRequest(t, req))
	require.Equal(t, fiber.StatusOK, status)

	resp := decodeResponse(t, body)
	assert.Equal(t, "Вы сказали: spoken phrase", resp.Response.Text)
}

func TestWebhookHandlesEmptyRepeatUtterance(t *testing.T) {
	t.Parallel()

	app := newTestApp(t, testSecret)
	status, body := doPost(t, app, testSecret, marshalRequest(t, repeatRequest("")))
	require.Equal(t, fiber.StatusOK, status)

	resp := decodeResponse(t, body)
	assert.NotEmpty(t, resp.Response.Text)
	assert.LessOrEqual(t, len([]rune(resp.Response.Text)), alice.MaxTextLength)
}

func TestWebhookTruncatesLongTextAndIdentifiers(t *testing.T) {
	t.Parallel()

	req := repeatRequest(strings.Repeat("a", 2000))
	req.Session.SessionID = strings.Repeat("s", 100)
	req.Session.MessageID = 123456789012

	app := newTestApp(t, testSecret)
	status, body := doPost(t, app, testSecret, marshalRequest(t, req))
	require.Equal(t, fiber.StatusOK, status)

	resp := decodeResponse(t, body)
	assert.Len(t, []rune(resp.Response.Text), alice.MaxTextLength)
	assert.Len(t, []rune(resp.Response.TTS), alice.MaxTTSLength)
	assert.Len(t, []rune(resp.Session.SessionID), alice.MaxSessionIDLength)
	assert.Equal(t, int64(99_999_999), resp.Session.MessageID)
}

func TestWebhookRouteOnlyServesAlicePath(t *testing.T) {
	t.Parallel()

	app := newTestApp(t, testSecret)

	unmountedStatus, _ := doPostPath(t, app, testSecret, "/api/v1/webhook", marshalRequest(t, newSessionRequest()))
	assert.Equal(t, fiber.StatusNotFound, unmountedStatus)

	aliceStatus, _ := doPostPath(t, app, testSecret, "/api/v1/alice/webhook", marshalRequest(t, newSessionRequest()))
	require.Equal(t, fiber.StatusOK, aliceStatus)
}

func TestWebhookNeverLogsSecret(t *testing.T) {
	t.Parallel()

	core, logs := observer.New(zapcore.WarnLevel)
	app := newTestAppWithLogger(t, testSecret, zap.New(core))

	const submittedSecret = "non-matching-secret"
	status, _ := doPost(t, app, submittedSecret, marshalRequest(t, newSessionRequest()))
	require.Equal(t, fiber.StatusUnauthorized, status)

	for _, entry := range logs.All() {
		assert.NotContains(t, entry.Message, testSecret)
		assert.NotContains(t, entry.Message, submittedSecret)
		for _, field := range entry.Context {
			assert.NotContains(t, field.String, testSecret)
			assert.NotContains(t, field.String, submittedSecret)
		}
	}
}

func TestWebhookRejectsMalformedJSON(t *testing.T) {
	t.Parallel()

	app := newTestApp(t, testSecret)
	status, body := doPost(t, app, testSecret, "{")

	assert.Equal(t, fiber.StatusBadRequest, status)

	var errResp fiberfx.ErrorResponse
	require.NoError(t, json.Unmarshal(body, &errResp))
	// validation.DecorateWithBodyEx + validation.Middleware phrasing.
	assert.Contains(t, errResp.Message, "unexpected end of JSON input")
	assert.Equal(t, fiber.StatusBadRequest, errResp.Code)
}

func TestWebhookLLMReplyShapedForTTS(t *testing.T) {
	t.Parallel()

	transport := newFakeCompletionTransport("Привет! Я Алиса. Чем могу помочь?")
	chatService, reg := newRealChat(t, transport)
	app := newTestAppWithChat(t, testSecret, chatService, zap.NewNop())

	req := repeatRequest("привет")
	req.State = &alice.RequestState{Session: json.RawMessage(`"state-token"`)}
	status, body := doPost(t, app, testSecret, marshalRequest(t, req))
	require.Equal(t, fiber.StatusOK, status)

	resp := decodeResponse(t, body)
	assert.Equal(t, "Привет! Я Алиса. Чем могу помочь?", resp.Response.Text)
	assert.Contains(t, resp.Response.TTS, "+")
	assert.Contains(t, resp.Response.TTS, "sil <[200]>")
	assert.NotContains(t, resp.Response.TTS, "<speak")
	assert.JSONEq(t, `"state-token"`, string(resp.SessionState))
	assert.Equal(t, int32(1), transport.calls.Load())
	assert.InDelta(t, 1.0, counterValue(t, reg, "alice_llm_requests_total"), 0.001)
	assert.Zero(t, counterValue(t, reg, "alice_llm_fallback_total"))
}

func TestWebhookForcedOutageFallbackInsideDeadline(t *testing.T) {
	t.Parallel()

	chatService, reg := newOutageChat(t)
	app := newTestAppWithChat(t, testSecret, chatService, zap.NewNop())

	started := time.Now()
	status, body := doPost(t, app, testSecret, marshalRequest(t, repeatRequest("open the door")))
	elapsed := time.Since(started)
	require.Equal(t, fiber.StatusOK, status)

	resp := decodeResponse(t, body)
	assert.Equal(t, "Вы сказали: open the door", resp.Response.Text)
	assert.Equal(t, "Вы сказали: open the door", resp.Response.TTS)
	assert.Less(t, elapsed, 4500*time.Millisecond)
	assert.InDelta(t, 1.0, counterValue(t, reg, "alice_llm_fallback_total"), 0.001)
}

// TestWebhookSlowUpstreamCutsOffBeforeCutoff is the gate-w2 deferred D10
// sleep-stub route test: a hanging LLM upstream through the real route must
// be cut off by the chat.Reply deadline chain and answer with the instant
// fallback well under the 4.5 s Alice cutoff (an instant-failing stub cannot
// prove this).
func TestWebhookSlowUpstreamCutsOffBeforeCutoff(t *testing.T) {
	t.Parallel()

	transport := newBlockingCompletionTransport()
	chatService, reg := newRealChat(t, transport)
	app := newTestAppWithChat(t, testSecret, chatService, zap.NewNop())

	started := time.Now()
	status, body := doPost(t, app, testSecret, marshalRequest(t, repeatRequest("open the door")))
	elapsed := time.Since(started)
	require.Equal(t, fiber.StatusOK, status)

	resp := decodeResponse(t, body)
	assert.Equal(t, "Вы сказали: open the door", resp.Response.Text)
	assert.Equal(t, "Вы сказали: open the door", resp.Response.TTS)
	assert.Greater(t, elapsed, time.Second,
		"the stub must actually hang until the deadline cuts it off")
	assert.Less(t, elapsed, 4500*time.Millisecond,
		"the route must answer under the 4.5 s Alice cutoff")
	assert.InDelta(t, 1.0, counterValue(t, reg, "alice_llm_fallback_total"), 0.001)
}

func TestWebhookAnonymousNeverCallsLLM(t *testing.T) {
	t.Parallel()

	transport := newFakeCompletionTransport("must not be used")
	chatService, reg := newRealChat(t, transport)
	app := newTestAppWithChat(t, testSecret, chatService, zap.NewNop())

	req := repeatRequest("hello there")
	req.Session.User = nil
	status, body := doPost(t, app, testSecret, marshalRequest(t, req))
	require.Equal(t, fiber.StatusOK, status)

	resp := decodeResponse(t, body)
	assert.Equal(t, "Вы сказали: hello there", resp.Response.Text)
	assert.Zero(t, transport.calls.Load())
	assert.Zero(t, counterValue(t, reg, "alice_llm_requests_total"))
}

func TestWebhookSessionStateEchoIsBounded(t *testing.T) {
	t.Parallel()

	app := newTestApp(t, testSecret)

	req := repeatRequest("echo state")
	req.State = &alice.RequestState{Session: json.RawMessage(`"` + strings.Repeat("s", 1100) + `"`)}

	status, body := doPost(t, app, testSecret, marshalRequest(t, req))
	require.Equal(t, fiber.StatusOK, status)

	resp := decodeResponse(t, body)
	assert.LessOrEqual(t, len(resp.SessionState), alice.MaxSessionStateBytes)
	assert.JSONEq(t, `null`, string(resp.SessionState))
}

func TestWebhookEchoesPlatformSessionState(t *testing.T) {
	t.Parallel()

	app := newTestApp(t, testSecret)

	// Platform request shape: the saved state arrives nested under state.session,
	// never as a top-level session_state field.
	body := `{"meta":{"locale":"ru-RU","timezone":"Europe/Moscow","client_id":"test-client"},` +
		`"session":{"message_id":2,"session_id":"session-1","skill_id":"skill-1",` +
		`"user":{"user_id":"user-1"},"new":false},` +
		`"request":{"command":"привет","original_utterance":"привет","type":"SimpleUtterance"},` +
		`"version":"1.0","state":{"session":{"value":10}}}`

	status, respBody := doPost(t, app, testSecret, body)
	require.Equal(t, fiber.StatusOK, status)

	resp := decodeResponse(t, respBody)
	assert.JSONEq(t, `{"value":10}`, string(resp.SessionState))
}

func TestWebhookDropsSessionStateWhenEncodedExceedsLimit(t *testing.T) {
	t.Parallel()

	app := newTestApp(t, testSecret)

	// 208 raw bytes, but the response encoder escapes every '<' to '\u003c'
	// (1208 bytes on the wire), over the 1 KB protocol cap.
	req := repeatRequest("echo state")
	req.State = &alice.RequestState{Session: json.RawMessage(`{"x":"` + strings.Repeat("<", 200) + `"}`)}
	status, body := doPost(t, app, testSecret, marshalRequest(t, req))
	require.Equal(t, fiber.StatusOK, status)

	resp := decodeResponse(t, body)
	assert.JSONEq(t, `null`, string(resp.SessionState))
}
