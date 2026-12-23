package chat

import (
	"context"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/capcom6/alice-companion/internal/alice"
	"github.com/capcom6/alice-companion/internal/iot"
	"github.com/capcom6/alice-companion/internal/llm"
	"github.com/capcom6/alice-companion/internal/memory"
	"github.com/capcom6/alice-companion/internal/tts"
	"go.uber.org/zap"
)

const (
	greetingText       = "Здравствуйте! Я ваш помощник. Чем я могу помочь?"
	echoPrefix         = "Вы сказали: "
	emptyUtteranceText = "Я вас не расслышал. Пожалуйста, повторите."
	rememberPrefix     = "запомни"
	forgetPrefix       = "забудь"
	rememberAckText    = "Хорошо, запомню."
	forgetAckText      = "Хорошо, забыла."

	// iotDeniedText refuses tool work for a turn outside the user allowlist.
	iotDeniedText = "Извините, управление устройствами вам недоступно."
	// iotUnavailableText refuses tool work when the device snapshot is missing.
	iotUnavailableText = "Дом сейчас недоступен, попробуйте позже."
)

// Service assembles the persona prompt, calls the LLM service under a
// wall-clock deadline and falls back instantly when no completion is
// available. Authorized turns may run a guarded IoT tool loop that answers
// with a local post-action report.
type Service struct {
	config     Config
	client     *llm.Service
	metrics    *Metrics
	dialogs    *DialogStore
	memory     *memory.Service
	locks      *userLocks
	logger     *zap.Logger
	persona    string
	iotService *iot.Service
	allowed    []string
	tools      []llm.Tool
	actions    []actionSpec
}

// New creates the chat pipeline service and precomputes the persona system
// message once: a non-empty Prompt is used verbatim, otherwise the default
// template is built around Config.Name. The IoT tool set and capability
// allowlist are fixed at construction so every request offers the same tools.
func New(
	config Config,
	client *llm.Service,
	metrics *Metrics,
	dialogs *DialogStore,
	memory *memory.Service,
	iotService *iot.Service,
	logger *zap.Logger,
) *Service {
	persona := config.Prompt
	if persona == "" {
		persona = personaTemplate(config.Name)
	}

	actions := v1ActionSpecs()

	return &Service{
		config:     config,
		client:     client,
		metrics:    metrics,
		dialogs:    dialogs,
		memory:     memory,
		locks:      newUserLocks(),
		logger:     logger,
		persona:    persona,
		iotService: iotService,
		allowed:    parseAllowedUserIDs(config.AllowedUserIDs),
		tools:      buildToolSet(actions),
		actions:    actions,
	}
}

// Reply runs one dialog turn and returns the full protocol response. The outer
// requestDeadline guard lives here so timing has a single owner. Turns for one
// user are serialized, so a forget cannot race a turn already in flight.
// Anonymous turns get only the greeting or echo fallback, never the LLM, and
// count as an IoT denial before any tool work. The remember and forget phrases
// are handled next - they bypass the new-session greeting so a first-turn
// "запомни ..." is still stored. New sessions then greet, and authorized turns
// run the LLM under Config.Deadline with the recalled facts in the system
// message and the tool guard note plus snapshot in the user-turn tail, falling
// back inline on any failure.
func (s *Service) Reply(ctx context.Context, req *alice.WebhookRequest) alice.Response {
	ctx, cancel := context.WithTimeout(ctx, requestDeadline)
	defer cancel()

	fallback := fallbackFor(req)

	userID := ""
	if req.Session.User != nil {
		userID = req.Session.User.UserID
	}
	utterance := strings.TrimSpace(req.Request.Command)
	if utterance == "" {
		utterance = strings.TrimSpace(req.Request.OriginalUtterance)
	}

	if userID == "" {
		if utterance != "" {
			s.metrics.IncDenied()
		}

		return alice.BuildResponse(req, fallback, tts.Safe(fallback))
	}

	// DEBUG identity log: the resolved session.user.user_id is the identity
	// the allowlist and the future rate limiter key on. application_id and
	// tokens are never logged here.
	s.logger.Debug("authorized turn", zap.String("user_id", userID))

	if utterance == "" {
		return alice.BuildResponse(req, fallback, tts.Safe(fallback))
	}

	key := DialogKey(userID, req.Session.SessionID)
	unlock, acquired := s.locks.acquire(ctx, key)
	if !acquired {
		s.metrics.IncFallback()

		return alice.BuildResponse(req, fallback, tts.Safe(fallback))
	}
	defer unlock()

	if fact, ok := matchPrefix(utterance, rememberPrefix); ok && fact != "" {
		if err := s.memory.Remember(ctx, userID, fact); err != nil {
			s.logger.Warn("remember failed", zap.Error(err))
		} else {
			return alice.BuildResponse(req, rememberAckText, tts.ShapeForTTS(rememberAckText))
		}
	}

	if _, ok := matchPrefix(utterance, forgetPrefix); ok {
		if err := s.memory.Forget(ctx, userID); err != nil {
			s.logger.Warn("forget failed", zap.Error(err))
		} else {
			s.dialogs.ClearUser(userID)

			return alice.BuildResponse(req, forgetAckText, tts.ShapeForTTS(forgetAckText))
		}
	}

	if req.Session.New {
		return alice.BuildResponse(req, fallback, tts.Safe(fallback))
	}

	return s.answerTurn(ctx, req, userID, utterance, key, fallback)
}

// answerTurn runs the authorized LLM turn. The allowlist decides whether the
// device snapshot is fetched and injected; the tool set itself stays identical
// on every turn so the request prefix remains cacheable. A completion without
// tool calls is spoken as text; tool calls enter the guarded tool loop.
func (s *Service) answerTurn(
	ctx context.Context,
	req *alice.WebhookRequest,
	userID, utterance, key, fallback string,
) alice.Response {
	runCtx, cancel := context.WithTimeout(ctx, s.config.Deadline)
	defer cancel()

	allowlisted := slices.Contains(s.allowed, userID)

	var snapshot *iot.Snapshot
	if allowlisted {
		fetched, err := s.iotService.Snapshot(runCtx)
		if err != nil {
			s.logger.Debug("snapshot unavailable", zap.Error(err))
		} else {
			snapshot = &fetched
		}
	}

	system := s.persona
	if facts, recallErr := s.memory.Recall(ctx, userID); recallErr != nil {
		s.logger.Debug("memory recall failed", zap.Error(recallErr))
	} else if len(facts) > 0 {
		system += memoryContext(facts)
	}

	userContent := utterance + toolGuardNote
	if snapshot != nil {
		userContent += snapshotContext(*snapshot)
	}

	messages := make([]llm.Message, 0, turnPairSize*MaxDialogTurns+turnPairSize)
	messages = append(messages, llm.Message{Role: "system", Content: system})
	messages = append(messages, s.dialogs.History(key)...)
	messages = append(messages, llm.Message{Role: "user", Content: userContent})

	completion, err := s.client.CompleteWithTools(runCtx, messages, s.tools)
	if err != nil {
		s.metrics.IncFallback()
		s.logger.Debug("instant fallback used", zap.Error(err))

		return alice.BuildResponse(req, fallback, tts.Safe(fallback))
	}

	if len(completion.ToolCalls) == 0 {
		return s.speakTextTurn(ctx, req, key, userID, utterance, fallback, completion.Content)
	}

	return s.runToolTurn(runCtx, req, allowlisted, snapshot, completion.ToolCalls)
}

// speakTextTurn sanitizes a plain-text completion, persists the dialog and
// memory turn and answers inline; an empty answer counts as instant fallback.
func (s *Service) speakTextTurn(
	ctx context.Context,
	req *alice.WebhookRequest,
	key, userID, utterance, fallback, content string,
) alice.Response {
	plain := tts.PlainText(content)
	if plain == "" {
		s.metrics.IncFallback()

		return alice.BuildResponse(req, fallback, tts.Safe(fallback))
	}

	s.dialogs.Append(key, utterance, plain)

	if memErr := s.memory.AppendTurn(ctx, userID, utterance, plain); memErr != nil {
		s.logger.Debug("append turn failed", zap.Error(memErr))
	}

	return alice.BuildResponse(req, plain, tts.ShapeForTTS(plain))
}

// runToolTurn executes the guarded tool loop in strict order: allowlist denial
// before any tool work, snapshot presence, wall-clock budget, then at most
// maxToolCallsPerTurn platform calls. The spoken answer is always the local
// deterministic report (D9-B) or the state-only degrade (D1); no second
// completion and no deferred result.
func (s *Service) runToolTurn(
	runCtx context.Context,
	req *alice.WebhookRequest,
	allowlisted bool,
	snapshot *iot.Snapshot,
	toolCalls []llm.ToolCall,
) alice.Response {
	if !allowlisted {
		s.metrics.IncDenied()

		return s.speak(req, iotDeniedText)
	}

	if snapshot == nil {
		return s.speak(req, iotUnavailableText)
	}

	if runCtx.Err() != nil {
		return s.degradeStateOnly(req, *snapshot)
	}

	calls := toolCalls
	if len(calls) > maxToolCallsPerTurn {
		s.logger.Debug("tool calls truncated to cap",
			zap.Int("offered", len(toolCalls)),
			zap.Int("cap", maxToolCallsPerTurn))
		calls = calls[:maxToolCallsPerTurn]
	}

	results := make([]stepResult, 0, len(calls))
	for _, call := range calls {
		step, platformFailed := s.executeToolCall(runCtx, *snapshot, call)
		if platformFailed && len(results) == 0 {
			return s.degradeStateOnly(req, *snapshot)
		}

		results = append(results, step)
	}

	return s.speak(req, buildActionReport(results))
}

// executeToolCall runs one control_device call: reject a call whose function
// name is not the control-device tool, decode arguments, check the
// capability allowlist, resolve the device against the snapshot, then post the
// action under the adapter's per-call timeout. platformFailed reports a
// transport-level failure with no per-step result, which the caller turns into
// the state-only degrade while nothing has been executed yet.
func (s *Service) executeToolCall(
	ctx context.Context,
	snapshot iot.Snapshot,
	call llm.ToolCall,
) (stepResult, bool) {
	if call.Name != controlDeviceName {
		return unknownToolNameStep(), false
	}
	args, err := decodeToolArguments(call.Arguments)
	if err != nil {
		return stepResult{
			name:    unknownStepName,
			phrase:  "",
			status:  iot.ActionStatusError,
			errText: unparsableReason,
		}, false
	}
	spec, ok := findAction(s.actions, args.Action)
	if !ok {
		return stepResult{
			name:    stepName(args.Device),
			phrase:  "",
			status:  iot.ActionStatusError,
			errText: unknownActionReason,
		}, false
	}

	device, ok := resolveDevice(snapshot, args.Device)
	if !ok {
		return stepResult{
			name:    stepName(args.Device),
			phrase:  "",
			status:  iot.ActionStatusError,
			errText: unknownDeviceReason,
		}, false
	}

	var value any
	if spec.numeric {
		if args.Value == nil || *args.Value < brightnessMin || *args.Value > brightnessMax {
			return stepResult{
				name:    device.Name,
				phrase:  "",
				status:  iot.ActionStatusError,
				errText: invalidValueReason,
			}, false
		}

		value = *args.Value
	} else {
		value = spec.onValue
	}

	request := iot.ActionRequest{
		Devices: []iot.DeviceAction{
			{
				ID: device.ID,
				Actions: []iot.CapabilityAction{
					{
						Type: spec.capability,
						State: map[string]any{
							"instance": spec.instance,
							"value":    value,
						},
					},
				},
			},
		},
	}

	phrase := actionPhraseFor(spec, value)
	results, execErr := s.iotService.ExecuteAction(ctx, request)
	if execErr != nil {
		return stepResult{
			name:    device.Name,
			phrase:  phrase,
			status:  iot.ActionStatusError,
			errText: platformErrPhrase(execErr),
		}, true
	}

	if len(results) == 0 {
		return stepResult{
			name:    device.Name,
			phrase:  phrase,
			status:  iot.ActionStatusError,
			errText: platformReason,
		}, true
	}

	step := stepResult{
		name:    device.Name,
		phrase:  phrase,
		status:  results[0].Status,
		errText: "",
	}
	if results[0].Status != iot.ActionStatusDone {
		step.errText = actionErrPhrase(results[0].ErrorCode)
	}

	return step, false
}

// degradeStateOnly speaks snapshot state with no actuation claim and counts
// the instant fallback: D1 inline answer, no deferred result.
func (s *Service) degradeStateOnly(req *alice.WebhookRequest, snapshot iot.Snapshot) alice.Response {
	s.metrics.IncFallback()

	return s.speak(req, stateOnlyAnswer(snapshot))
}

// speak renders one deterministic answer as protocol text and shaped TTS.
func (s *Service) speak(req *alice.WebhookRequest, text string) alice.Response {
	plain := tts.PlainText(text)

	return alice.BuildResponse(req, plain, tts.ShapeForTTS(plain))
}

// matchPrefix strips a case-insensitive trigger prefix from the utterance and
// returns the trimmed remainder. A letter or digit directly after the prefix
// keeps the match inside a word (for example "запомнила"), so it is rejected.
// The Cyrillic trigger maps case-fold without changing byte length, so the
// prefix slice stays valid for the input.
func matchPrefix(s, prefix string) (string, bool) {
	if len(s) < len(prefix) || !strings.EqualFold(s[:len(prefix)], prefix) {
		return "", false
	}

	rest := s[len(prefix):]
	if rest != "" {
		first, _ := utf8.DecodeRuneInString(rest)
		if unicode.IsLetter(first) || unicode.IsDigit(first) || first == '_' {
			return "", false
		}
	}

	return strings.TrimSpace(rest), true
}

// parseAllowedUserIDs splits the configured comma-separated privileged
// identity list, dropping empty entries. An empty result fails closed: the
// IoT tool path stays denied for everyone.
func parseAllowedUserIDs(raw string) []string {
	parts := strings.Split(raw, ",")
	ids := make([]string, 0, len(parts))

	for _, part := range parts {
		if id := strings.TrimSpace(part); id != "" {
			ids = append(ids, id)
		}
	}

	return ids
}

// stepName picks the spoken name for a step that failed before a device was
// resolved: the model's own reference, or a generic label.
func stepName(reference string) string {
	if name := strings.TrimSpace(reference); name != "" {
		return name
	}

	return unknownStepName
}

// memoryContext renders the recalled facts as an addition to the persona
// system message.
func memoryContext(facts []string) string {
	var builder strings.Builder

	builder.WriteString("\n\nФакты о пользователе:")
	for _, fact := range facts {
		builder.WriteString("\n- ")
		builder.WriteString(fact)
	}

	return builder.String()
}

// fallbackFor picks the instant W1 answer: the greeting for a new session,
// otherwise the echo (or the empty-utterance text).
func fallbackFor(req *alice.WebhookRequest) string {
	if req.Session.New {
		return greetingText
	}

	return echoText(req.Request.Command, req.Request.OriginalUtterance)
}

func echoText(command, original string) string {
	phrase := command
	if phrase == "" {
		phrase = original
	}
	if phrase == "" {
		return emptyUtteranceText
	}

	return echoPrefix + phrase
}
