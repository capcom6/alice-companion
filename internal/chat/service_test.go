package chat_test

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/capcom6/alice-companion/internal/db/migrations"
	"github.com/capcom6/alice-companion/internal/iot"
	"github.com/capcom6/alice-companion/internal/llm"
	"github.com/capcom6/alice-companion/internal/memory"
	"github.com/capcom6/alice-companion/internal/tools"
	"github.com/capcom6/alice-companion/internal/tts"
	"github.com/go-core-fx/goosefx"
	"github.com/go-core-fx/sqlfx"
	"github.com/pressly/goose/v3/database"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/sqlitedialect"
	"go.uber.org/zap"

	_ "modernc.org/sqlite" // required: registers the pure-Go "sqlite" database/sql driver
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

// counterValue reads one counter's value from a registry by exact metric
// name. The llm and iot request counters live inside their modules' services,
// so tests observe them through the registry the services were built with.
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

type promptTurn struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type promptBody struct {
	Messages []promptTurn     `json:"messages"`
	Tools    []map[string]any `json:"tools"`
}

// fakeLLMTransport is a controllable HTTP transport for the real llm.Service.
type fakeLLMTransport struct {
	mu      sync.Mutex
	answer  string
	status  int
	block   bool
	calls   int
	prompts [][]promptTurn
	tools   [][]map[string]any
	// payloads, when set, are served verbatim in order (the last one repeats)
	// so a test can script tool-call completions.
	payloads []string
}

func newFakeLLMTransport(answer string) *fakeLLMTransport {
	return &fakeLLMTransport{answer: answer, status: http.StatusOK}
}

// newScriptedTransport serves the given raw completion payloads in order.
func newScriptedTransport(payloads ...string) *fakeLLMTransport {
	return &fakeLLMTransport{status: http.StatusOK, payloads: payloads}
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
				tr.tools = append(tr.tools, parsed.Tools)
			}
		}
	}
	answer, status, block := tr.answer, tr.status, tr.block
	payload := ""
	if len(tr.payloads) > 0 {
		index := tr.calls - 1
		if index >= len(tr.payloads) {
			index = len(tr.payloads) - 1
		}
		payload = tr.payloads[index]
	}
	tr.mu.Unlock()

	if block {
		<-req.Context().Done()

		return nil, req.Context().Err()
	}

	if payload == "" {
		payload = fmt.Sprintf(completionPayloadFmt, answer)
	}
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

// gatedLLMTransport blocks the first LLM call until released, so a second
// request can be issued while the first turn is still in flight.
type gatedLLMTransport struct {
	answer  string
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func newGatedLLMTransport(answer string) *gatedLLMTransport {
	return &gatedLLMTransport{
		answer:  answer,
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
}

func (tr *gatedLLMTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	tr.once.Do(func() { close(tr.entered) })
	<-tr.release

	payload := fmt.Sprintf(completionPayloadFmt, tr.answer)

	return &http.Response{
		StatusCode: http.StatusOK,
		Status:     strconv.Itoa(http.StatusOK) + " " + http.StatusText(http.StatusOK),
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

// toolsState returns the tools parameter captured on every completion request.
func (tr *fakeLLMTransport) toolsState() [][]map[string]any {
	tr.mu.Lock()
	defer tr.mu.Unlock()

	out := make([][]map[string]any, len(tr.tools))
	copy(out, tr.tools)

	return out
}

func testChatConfig(deadline time.Duration) chat.Config {
	return chat.Config{
		Deadline: deadline,
		Name:     testPersonaName,
		Prompt:   "",
	}
}

// testHarness bundles one chat service with its LLM, IoT and memory
// collaborators over a migrated in-memory SQLite database. All module
// counters register on one registry so tests can read them by FQName.
type testHarness struct {
	service    *chat.Service
	metrics    *chat.Metrics
	reg        *prometheus.Registry
	memService *memory.Service
	memMetrics *memory.Metrics
	db         *bun.DB
	dialogs    *chat.DialogStore
}

// unexpectedIOTTransport fails any platform call: non-IoT tests must never
// reach the adapter.
type unexpectedIOTTransport struct{}

func (unexpectedIOTTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("unexpected iot call")
}

// openMigratedDB opens an in-memory SQLite database through the same sqlfx
// path as production and applies the embedded goose migrations.
func openMigratedDB(t *testing.T) *bun.DB {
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

	return bunDB
}

// newHarnessOn builds a chat service on the given database: a fresh service
// over an existing handle simulates a session or process restart.
func newHarnessOn(t *testing.T, bunDB *bun.DB, transport http.RoundTripper, cfg chat.Config) *testHarness {
	t.Helper()

	reg := prometheus.NewRegistry()
	llmCfg := llm.Config{
		BaseURL:   "http://llm.test/v1",
		Model:     "test-model",
		APIKey:    "sk-test-key",
		Timeout:   2500 * time.Millisecond,
		MaxTokens: 64,
	}
	llmService := llm.NewServiceWithRegisterer(reg, llmCfg, &http.Client{Transport: transport}, zap.NewNop())

	memMetrics := memory.NewMetricsWith(reg)
	memService := memory.New(memory.NewRepository(bunDB), memMetrics)
	dialogs := chat.NewDialogStore()

	iotService := iot.NewServiceWithRegisterer(
		reg,
		iot.Config{Token: "", Timeout: time.Second},
		&http.Client{Transport: unexpectedIOTTransport{}},
		zap.NewNop(),
	)
	chatMetrics := chat.NewMetricsWith(reg)

	svc := chat.New(
		cfg,
		llmService,
		chatMetrics,
		dialogs,
		memService,
		iotService,
		tools.NewService(iotService, zap.NewNop()),
		zap.NewNop(),
	)

	return &testHarness{
		service:    svc,
		metrics:    chatMetrics,
		reg:        reg,
		memService: memService,
		memMetrics: memMetrics,
		db:         bunDB,
		dialogs:    dialogs,
	}
}

func newHarness(t *testing.T, transport http.RoundTripper, cfg chat.Config) *testHarness {
	t.Helper()

	return newHarnessOn(t, openMigratedDB(t), transport, cfg)
}

func newService(
	t *testing.T,
	transport http.RoundTripper,
	cfg chat.Config,
) *testHarness {
	t.Helper()

	return newHarness(t, transport, cfg)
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
		harness := newService(t, transport, testChatConfig(testServiceDeadline))
		req := authorizedTurn(probe.utterance)

		resp := harness.service.Reply(context.Background(), &req)
		text, shaped := resp.Response.Text, resp.Response.TTS

		require.NotEmpty(t, text, probe.name)
		require.NotEmpty(t, shaped, probe.name)
		assert.LessOrEqual(t, countSentences(text), tts.MaxSentences, probe.name)
		assert.NotContains(t, shaped, "<speak", probe.name)
		for _, markup := range probe.wantMarkup {
			assert.Contains(t, shaped, markup, probe.name)
		}
		assert.InDelta(t, 1.0, counterValue(t, harness.reg, "alice_llm_requests_total"), 0.001, probe.name)
		assert.Zero(t, testutil.ToFloat64(harness.metrics.Fallbacks), probe.name)

		_, prompts := transport.state()
		require.NotEmpty(t, prompts, probe.name)
		require.NotEmpty(t, prompts[0], probe.name)
		assert.Equal(t, "system", prompts[0][0].Role, probe.name)
		assert.Contains(t, prompts[0][0].Content, "Алиса", probe.name)
		assert.Contains(t, prompts[0][0].Content, "коротко", probe.name)
		last := prompts[0][len(prompts[0])-1]
		assert.Equal(t, "user", last.Role, probe.name)
		assert.Contains(t, last.Content, probe.utterance, probe.name)
	}
}

func TestServiceDefaultPersonaIsByteIdentical(t *testing.T) {
	t.Parallel()

	const legacyPersona = "Ты Алиса, дружелюбный голосовой помощник. " +
		"Отвечай по-русски, коротко и простыми предложениями (не больше трёх). " +
		"Не используй Markdown, обычный SSML или технические термины. " +
		"Если не знаешь ответ, честно скажи об этом."

	transport := newFakeLLMTransport("Коротко.")
	harness := newService(t, transport, testChatConfig(testServiceDeadline))
	req := authorizedTurn("привет")

	_ = harness.service.Reply(context.Background(), &req)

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
	harness := newService(t, transport, cfg)
	req := authorizedTurn("привет")

	_ = harness.service.Reply(context.Background(), &req)

	_, prompts := transport.state()
	require.NotEmpty(t, prompts)
	require.NotEmpty(t, prompts[0])
	assert.Equal(t, "Только свой системный текст.", prompts[0][0].Content)
	assert.NotContains(t, prompts[0][0].Content, testPersonaName)
}

func TestServiceNewSessionGreetsWithoutLLM(t *testing.T) {
	t.Parallel()

	transport := newFakeLLMTransport("must not be used")
	harness := newService(t, transport, testChatConfig(testServiceDeadline))
	req := authorizedTurn("привет")
	req.Session.New = true

	resp := harness.service.Reply(context.Background(), &req)

	assert.Contains(t, resp.Response.Text, "Здравствуйте")
	assert.NotContains(t, resp.Response.TTS, "<")
	calls, _ := transport.state()
	assert.Zero(t, calls)
	assert.Zero(t, counterValue(t, harness.reg, "alice_llm_requests_total"))
}

func TestServiceFallbackOnLLMError(t *testing.T) {
	t.Parallel()

	harness := newService(t, newOutageTransport(), testChatConfig(50*time.Millisecond))
	req := authorizedTurn("open the door")

	resp := harness.service.Reply(context.Background(), &req)

	assert.Equal(t, "Вы сказали: open the door", resp.Response.Text)
	assert.Equal(t, "Вы сказали: open the door", resp.Response.TTS)
	assert.InDelta(t, 1.0, testutil.ToFloat64(harness.metrics.Fallbacks), 0.001)
	assert.InDelta(t, 1.0, counterValue(t, harness.reg, "alice_llm_requests_total"), 0.001)
}

func TestServiceFallbackOnDeadline(t *testing.T) {
	t.Parallel()

	harness := newService(t, newBlockingTransport(), testChatConfig(20*time.Millisecond))
	req := authorizedTurn("are you there")

	started := time.Now()
	resp := harness.service.Reply(context.Background(), &req)
	elapsed := time.Since(started)

	assert.Equal(t, "Вы сказали: are you there", resp.Response.Text)
	assert.Less(t, elapsed, 500*time.Millisecond)
	assert.InDelta(t, 1.0, testutil.ToFloat64(harness.metrics.Fallbacks), 0.001)
}

func TestServiceAnonymousNeverCallsLLM(t *testing.T) {
	t.Parallel()

	transport := newFakeLLMTransport("must not be used")
	harness := newService(t, transport, testChatConfig(testServiceDeadline))
	req := authorizedTurn("hello there")
	req.Session.User = nil

	resp := harness.service.Reply(context.Background(), &req)

	assert.Equal(t, "Вы сказали: hello there", resp.Response.Text)
	calls, _ := transport.state()
	assert.Zero(t, calls)
	assert.Zero(t, counterValue(t, harness.reg, "alice_llm_requests_total"))
	assert.Zero(t, testutil.ToFloat64(harness.metrics.Fallbacks))
}

func TestServiceHistoryStaysBounded(t *testing.T) {
	t.Parallel()

	transport := newFakeLLMTransport("Коротко. Я здесь.")
	harness := newService(t, transport, testChatConfig(testServiceDeadline))

	for range chat.MaxDialogTurns * 2 {
		req := authorizedTurn("сообщение")
		_ = harness.service.Reply(context.Background(), &req)
	}

	_, prompts := transport.state()
	require.NotEmpty(t, prompts)
	assert.LessOrEqual(t, len(prompts[len(prompts)-1]), 2*chat.MaxDialogTurns+2)
}

var rememberProbes = []struct {
	name      string
	utterance string
	wantFact  string
}{
	{name: "typical-lowercase", utterance: "запомни меня зовут Аня", wantFact: "меня зовут Аня"},
	{name: "uppercase-prefix", utterance: "ЗАПОМНИ цвет машины", wantFact: "цвет машины"},
	{name: "title-case-prefix", utterance: "Запомни кофе без сахара", wantFact: "кофе без сахара"},
	{name: "bare-prefix-falls-through", utterance: "запомни", wantFact: ""},
	{name: "prefix-not-at-start", utterance: "можешь запомни кофе", wantFact: ""},
	{name: "prefix-continues-word", utterance: "запомнила мой адрес?", wantFact: ""},
	{name: "uppercase-prefix-continues-word", utterance: "ЗАПОМНИЛА мой адрес?", wantFact: ""},
}

func TestServiceRememberPhrase(t *testing.T) {
	t.Parallel()

	for _, probe := range rememberProbes {
		t.Run(probe.name, func(t *testing.T) {
			t.Parallel()

			ctx := context.Background()
			transport := newFakeLLMTransport("Перехватываю.")
			harness := newHarness(t, transport, testChatConfig(testServiceDeadline))
			req := authorizedTurn(probe.utterance)

			resp := harness.service.Reply(ctx, &req)

			calls, _ := transport.state()
			assert.InDelta(t, 0.0, testutil.ToFloat64(harness.memMetrics.Hits), 0.001)

			facts, err := harness.memService.Recall(ctx, "user-1")
			require.NoError(t, err)

			if probe.wantFact != "" {
				assert.Contains(t, resp.Response.Text, "запомню")
				assert.NotEmpty(t, resp.Response.TTS)
				assert.Zero(t, calls, "the remember acknowledgement must not call the LLM")
				require.Equal(t, []string{probe.wantFact}, facts)
			} else {
				assert.Equal(t, "Перехватываю.", resp.Response.Text)
				assert.Equal(t, 1, calls)
				assert.Empty(t, facts)
			}
		})
	}
}

func TestServiceForgetClearsMemory(t *testing.T) {
	t.Parallel()

	for _, phrase := range []string{"забудь", "забудь всё"} {
		t.Run(phrase, func(t *testing.T) {
			t.Parallel()

			ctx := context.Background()
			transport := newFakeLLMTransport("не используется")
			harness := newHarness(t, transport, testChatConfig(testServiceDeadline))

			require.NoError(t, harness.memService.Remember(ctx, "user-1", "любит чай"))
			require.NoError(t, harness.memService.AppendTurn(ctx, "user-1", "вопрос", "ответ"))

			req := authorizedTurn(phrase)
			resp := harness.service.Reply(ctx, &req)

			assert.Contains(t, resp.Response.Text, "забыла")
			assert.NotEmpty(t, resp.Response.TTS)
			calls, _ := transport.state()
			assert.Zero(t, calls, "the forget acknowledgement must not call the LLM")
			assert.InDelta(t, 0.0, testutil.ToFloat64(harness.memMetrics.Hits), 0.001)

			facts, err := harness.memService.Recall(ctx, "user-1")
			require.NoError(t, err)
			assert.Empty(t, facts)

			var factRows int
			err = harness.db.NewSelect().Table("memory_facts").ColumnExpr("count(*)").
				Where("user_id = ?", "user-1").Scan(ctx, &factRows)
			require.NoError(t, err)
			assert.Zero(t, factRows)

			var turnRows int
			err = harness.db.NewSelect().Table("memory_turns").ColumnExpr("count(*)").
				Where("user_id = ?", "user-1").Scan(ctx, &turnRows)
			require.NoError(t, err)
			assert.Zero(t, turnRows)
		})
	}
}

func TestServiceForgetPrefixRequiresWordBoundary(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	transport := newFakeLLMTransport("Отвечаю.")
	harness := newHarness(t, transport, testChatConfig(testServiceDeadline))
	require.NoError(t, harness.memService.Remember(ctx, "user-1", "любит чай"))

	req := authorizedTurn("забудьте всё")
	resp := harness.service.Reply(ctx, &req)

	assert.Equal(t, "Отвечаю.", resp.Response.Text)
	calls, _ := transport.state()
	assert.Equal(t, 1, calls, "a word continuing the prefix must reach the LLM")
	facts, err := harness.memService.Recall(ctx, "user-1")
	require.NoError(t, err)
	assert.Equal(t, []string{"любит чай"}, facts, "the stored fact must survive the non-command")
}

func TestServiceForgetWaitsForInFlightTurn(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	transport := newGatedLLMTransport("Старый ответ.")
	harness := newHarness(t, transport, testChatConfig(testServiceDeadline))

	turnDone := make(chan struct{})
	go func() {
		defer close(turnDone)
		req := authorizedTurn("старый вопрос")
		_ = harness.service.Reply(ctx, &req)
	}()

	select {
	case <-transport.entered:
	case <-time.After(time.Second):
		t.Fatal("the first turn never reached the LLM")
	}

	forgetDone := make(chan struct{})
	go func() {
		defer close(forgetDone)
		req := authorizedTurn("забудь")
		_ = harness.service.Reply(ctx, &req)
	}()

	select {
	case <-forgetDone:
		t.Fatal("forget completed while a turn for the same user was in flight")
	case <-time.After(50 * time.Millisecond):
	}

	close(transport.release)

	select {
	case <-turnDone:
	case <-time.After(time.Second):
		t.Fatal("the first turn did not finish")
	}
	select {
	case <-forgetDone:
	case <-time.After(time.Second):
		t.Fatal("forget did not finish after the in-flight turn was released")
	}

	assert.Empty(t, harness.dialogs.History(chat.DialogKey("user-1", "session-1")))

	facts, err := harness.memService.Recall(ctx, "user-1")
	require.NoError(t, err)
	assert.Empty(t, facts)

	var turnRows int
	err = harness.db.NewSelect().Table("memory_turns").ColumnExpr("count(*)").
		Where("user_id = ?", "user-1").Scan(ctx, &turnRows)
	require.NoError(t, err)
	assert.Zero(t, turnRows, "the stale turn must not be persisted after forget")
}

func TestServiceRecallRoundTripAcrossSessions(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	cfg := testChatConfig(testServiceDeadline)

	transportA := newFakeLLMTransport("Хорошо.")
	harnessA := newHarness(t, transportA, cfg)
	reqA := authorizedTurn("запомни я люблю чай")
	respA := harnessA.service.Reply(ctx, &reqA)
	require.Contains(t, respA.Response.Text, "запомню")

	// Session restart: a fresh service (new DialogStore, new repository
	// instance) over the same database must recall the stored fact.
	transportB := newFakeLLMTransport("Конечно, вы любите чай.")
	harnessB := newHarnessOn(t, harnessA.db, transportB, cfg)
	reqB := authorizedTurn("что я люблю?")
	_ = harnessB.service.Reply(ctx, &reqB)

	calls, prompts := transportB.state()
	require.Equal(t, 1, calls)
	require.NotEmpty(t, prompts)
	require.NotEmpty(t, prompts[0])
	assert.Equal(t, "system", prompts[0][0].Role)
	assert.Contains(t, prompts[0][0].Content, "Факты о пользователе")
	assert.Contains(t, prompts[0][0].Content, "я люблю чай")
	assert.InDelta(t, 1.0, testutil.ToFloat64(harnessB.memMetrics.Hits), 0.001)
}

func TestServiceAnonymousRememberStoresNothing(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	transport := newFakeLLMTransport("must not be used")
	harness := newHarness(t, transport, testChatConfig(testServiceDeadline))
	req := authorizedTurn("запомни секрет")
	req.Session.User = nil

	resp := harness.service.Reply(ctx, &req)

	assert.Equal(t, "Вы сказали: запомни секрет", resp.Response.Text)
	calls, _ := transport.state()
	assert.Zero(t, calls)
	assert.InDelta(t, 0.0, testutil.ToFloat64(harness.memMetrics.Hits), 0.001)

	var factRows int
	err := harness.db.NewSelect().Table("memory_facts").ColumnExpr("count(*)").Scan(ctx, &factRows)
	require.NoError(t, err)
	assert.Zero(t, factRows)

	var turnRows int
	err = harness.db.NewSelect().Table("memory_turns").ColumnExpr("count(*)").Scan(ctx, &turnRows)
	require.NoError(t, err)
	assert.Zero(t, turnRows)
}

func TestServiceRememberOnNewSession(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	transport := newFakeLLMTransport("must not be used")
	harness := newHarness(t, transport, testChatConfig(testServiceDeadline))
	req := authorizedTurn("запомни меня зовут Аня")
	req.Session.New = true

	resp := harness.service.Reply(ctx, &req)

	assert.Contains(t, resp.Response.Text, "запомню")
	assert.NotEmpty(t, resp.Response.TTS)
	calls, _ := transport.state()
	assert.Zero(t, calls, "the remember acknowledgement must not call the LLM")

	facts, err := harness.memService.Recall(ctx, "user-1")
	require.NoError(t, err)
	require.Equal(t, []string{"меня зовут Аня"}, facts)
}

func TestServiceForgetClearsDialogHistory(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	transport := newFakeLLMTransport("Коротко. Я отвечаю.")
	harness := newHarness(t, transport, testChatConfig(testServiceDeadline))

	// Populate the short-term dialog store for two different users.
	reqUser1 := authorizedTurn("первый вопрос")
	_ = harness.service.Reply(ctx, &reqUser1)

	reqUser2 := authorizedTurn("второй вопрос")
	reqUser2.Session.User = &alice.User{UserID: "user-2"}
	reqUser2.Session.SessionID = "session-2"
	_ = harness.service.Reply(ctx, &reqUser2)

	require.NotEmpty(t, harness.dialogs.History(chat.DialogKey("user-1", "session-1")))
	require.NotEmpty(t, harness.dialogs.History(chat.DialogKey("user-2", "session-2")))

	forgetReq := authorizedTurn("забудь")
	resp := harness.service.Reply(ctx, &forgetReq)
	require.Contains(t, resp.Response.Text, "забыла")

	assert.Empty(t, harness.dialogs.History(chat.DialogKey("user-1", "session-1")),
		"forget must clear the user's short-term dialog history")
	assert.NotEmpty(t, harness.dialogs.History(chat.DialogKey("user-2", "session-2")),
		"another user's dialog history must stay untouched")
}
