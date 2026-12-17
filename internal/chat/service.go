package chat

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/capcom6/alice-companion/internal/alice"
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
)

// Service assembles the persona prompt, calls the concrete LLM client under a
// wall-clock deadline and falls back instantly when no completion is available.
type Service struct {
	config  Config
	client  *llm.Client
	metrics *llm.Metrics
	dialogs *DialogStore
	memory  *memory.Service
	locks   *userLocks
	logger  *zap.Logger
	persona string
}

// New creates the chat pipeline service and precomputes the persona system
// message once: a non-empty Prompt is used verbatim, otherwise the default
// template is built around Config.Name.
func New(
	config Config,
	client *llm.Client,
	metrics *llm.Metrics,
	dialogs *DialogStore,
	memory *memory.Service,
	logger *zap.Logger,
) *Service {
	persona := config.Prompt
	if persona == "" {
		persona = personaTemplate(config.Name)
	}

	return &Service{
		config:  config,
		client:  client,
		metrics: metrics,
		dialogs: dialogs,
		memory:  memory,
		locks:   newUserLocks(),
		logger:  logger,
		persona: persona,
	}
}

// Reply runs one dialog turn and returns the full protocol response. The outer
// requestDeadline guard lives here so timing has a single owner. Turns for one
// user are serialized, so a forget cannot race a turn already in flight.
// Anonymous turns and empty utterances get only the greeting or echo fallback, never the
// LLM. The remember and forget phrases are handled next - they bypass the
// new-session greeting so a first-turn "запомни ..." is still stored. New
// sessions then greet, and authorized turns run the LLM under Config.Deadline
// with the recalled facts injected into the system message, falling back
// inline on any failure.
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

	if userID == "" || utterance == "" {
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

	runCtx, cancelInner := context.WithTimeout(ctx, s.config.Deadline)
	defer cancelInner()

	system := s.persona
	if facts, recallErr := s.memory.Recall(ctx, userID); recallErr != nil {
		s.logger.Debug("memory recall failed", zap.Error(recallErr))
	} else if len(facts) > 0 {
		system += memoryContext(facts)
	}

	messages := make([]llm.Message, 0, turnPairSize*MaxDialogTurns+turnPairSize)
	messages = append(messages, llm.Message{Role: "system", Content: system})
	messages = append(messages, s.dialogs.History(key)...)
	messages = append(messages, llm.Message{Role: "user", Content: utterance})

	answer, err := s.client.Complete(runCtx, messages)
	if err != nil {
		s.metrics.IncFallback()
		s.logger.Debug("instant fallback used", zap.Error(err))

		return alice.BuildResponse(req, fallback, tts.Safe(fallback))
	}

	plain := tts.PlainText(answer)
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
