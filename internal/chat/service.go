package chat

import (
	"context"
	"strings"
	"time"

	"github.com/capcom6/alice-companion/internal/alice"
	"github.com/capcom6/alice-companion/internal/llm"
	"go.uber.org/zap"
)

const (
	// RequestDeadline is the handler guard, leaving margin under the 4.5 s cutoff.
	RequestDeadline = 3 * time.Second
	// DefaultServiceDeadline is the chat guard, inner to the handler guard.
	DefaultServiceDeadline = 2800 * time.Millisecond
)

const personaPrompt = "Ты Алиса, дружелюбный голосовой помощник. " +
	"Отвечай по-русски, коротко и простыми предложениями (не больше трёх). " +
	"Не используй Markdown, обычный SSML или технические термины. " +
	"Если не знаешь ответ, честно скажи об этом."

// Config holds the chat pipeline timing settings.
type Config struct {
	Deadline time.Duration
}

// Service assembles the persona prompt, calls the concrete LLM client under a
// wall-clock deadline and falls back instantly when no completion is available.
type Service struct {
	config  Config
	client  *llm.Client
	metrics *llm.Metrics
	dialogs *DialogStore
	logger  *zap.Logger
}

// New creates the chat pipeline service.
func New(
	config Config,
	client *llm.Client,
	metrics *llm.Metrics,
	dialogs *DialogStore,
	logger *zap.Logger,
) *Service {
	return &Service{
		config:  config,
		client:  client,
		metrics: metrics,
		dialogs: dialogs,
		logger:  logger,
	}
}

// Reply returns the spoken text and the TTS-shaped text for one authorized turn.
// The instant W1 greeting/echo answer is computed first and kept by default.
func (s *Service) Reply(ctx context.Context, req *alice.WebhookRequest) (string, string) {
	fallback := alice.Reply(req)
	text := fallback.Response.Text
	shaped := fallback.Response.TTS

	userID := ""
	if req.Session.User != nil {
		userID = req.Session.User.UserID
	}
	if userID == "" {
		return text, shaped
	}

	utterance := strings.TrimSpace(req.Request.Command)
	if utterance == "" {
		utterance = strings.TrimSpace(req.Request.OriginalUtterance)
	}
	if utterance == "" {
		return text, shaped
	}

	runCtx, cancel := context.WithTimeout(ctx, s.config.Deadline)
	defer cancel()

	key := DialogKey(userID, req.Session.SessionID)
	messages := make([]llm.Message, 0, turnPairSize*MaxDialogTurns+turnPairSize)
	messages = append(messages, llm.Message{Role: "system", Content: personaPrompt})
	messages = append(messages, s.dialogs.History(key)...)
	messages = append(messages, llm.Message{Role: "user", Content: utterance})

	answer, err := s.client.Complete(runCtx, messages)
	if err != nil {
		s.metrics.IncFallback()
		s.logger.Debug("instant fallback used", zap.Error(err))

		return text, shaped
	}

	plain := PlainText(answer)
	if plain == "" {
		s.metrics.IncFallback()

		return text, shaped
	}

	s.dialogs.Append(key, utterance, plain)

	return plain, ShapeForTTS(plain)
}
