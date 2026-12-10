package chat

import (
	"context"
	"strings"

	"github.com/capcom6/alice-companion/internal/alice"
	"github.com/capcom6/alice-companion/internal/llm"
	"github.com/capcom6/alice-companion/internal/tts"
	"go.uber.org/zap"
)

const (
	greetingText       = "Здравствуйте! Я ваш помощник. Чем я могу помочь?"
	echoPrefix         = "Вы сказали: "
	emptyUtteranceText = "Я вас не расслышал. Пожалуйста, повторите."
)

// Service assembles the persona prompt, calls the concrete LLM client under a
// wall-clock deadline and falls back instantly when no completion is available.
type Service struct {
	config  Config
	client  *llm.Client
	metrics *llm.Metrics
	dialogs *DialogStore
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
		logger:  logger,
		persona: persona,
	}
}

// Reply runs one dialog turn and returns the full protocol response. The outer
// requestDeadline guard lives here so timing has a single owner. New sessions,
// anonymous turns and empty utterances get only the greeting or echo fallback,
// never the LLM; authorized turns run the LLM under Config.Deadline and fall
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

	if req.Session.New || userID == "" || utterance == "" {
		return alice.BuildResponse(req, fallback, tts.Safe(fallback))
	}

	runCtx, cancelInner := context.WithTimeout(ctx, s.config.Deadline)
	defer cancelInner()

	key := DialogKey(userID, req.Session.SessionID)
	messages := make([]llm.Message, 0, turnPairSize*MaxDialogTurns+turnPairSize)
	messages = append(messages, llm.Message{Role: "system", Content: s.persona})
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

	return alice.BuildResponse(req, plain, tts.ShapeForTTS(plain))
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
