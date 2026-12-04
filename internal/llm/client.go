package llm

import (
	"context"
	"fmt"
	"strings"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/packages/param"
	"go.uber.org/zap"
)

const redactionPlaceholder = "[REDACTED]"

// Client is an OpenAI-compatible completion client. A nil SDK client means the
// LLM is not configured and every completion fails fast into the fallback path.
type Client struct {
	client  *openai.Client
	config  Config
	metrics *Metrics
	logger  *zap.Logger
}

// NewClient wraps the injected SDK client. A nil client keeps the process
// bootable in fallback-only mode.
func NewClient(config Config, client *openai.Client, metrics *Metrics, logger *zap.Logger) *Client {
	return &Client{client: client, config: config, metrics: metrics, logger: logger}
}

// Complete requests one chat completion under the configured wall-clock timeout.
func (c *Client) Complete(ctx context.Context, messages []Message) (string, error) {
	c.metrics.IncRequest()

	if c.client == nil {
		return "", fmt.Errorf("completion unavailable: %w", ErrUnavailable)
	}

	callCtx, cancel := context.WithTimeout(ctx, c.config.Timeout)
	defer cancel()

	params := openai.ChatCompletionNewParams{
		Messages:            toMessages(messages),
		Model:               c.config.Model,
		MaxCompletionTokens: param.NewOpt(int64(c.config.MaxTokens)),
	}

	completion, err := c.client.Chat.Completions.New(callCtx, params)
	// A 200 with a JSON null body decodes to a nil completion and no error.
	if err != nil || completion == nil ||
		len(completion.Choices) == 0 || strings.TrimSpace(completion.Choices[0].Message.Content) == "" {
		c.logger.Debug("LLM completion failed", zap.String("error", c.errorText(err)))

		return "", fmt.Errorf("completion unavailable: %w", ErrUnavailable)
	}

	return completion.Choices[0].Message.Content, nil
}

func (c *Client) errorText(err error) string {
	if err == nil {
		return "empty completion"
	}

	return redact(err.Error(), c.config.APIKey)
}

func toMessages(messages []Message) []openai.ChatCompletionMessageParamUnion {
	out := make([]openai.ChatCompletionMessageParamUnion, 0, len(messages))

	for _, message := range messages {
		switch message.Role {
		case "system":
			out = append(out, openai.SystemMessage(message.Content))
		case "assistant":
			out = append(out, openai.AssistantMessage(message.Content))
		default:
			out = append(out, openai.UserMessage(message.Content))
		}
	}

	return out
}

func redact(text string, secrets ...string) string {
	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, redactionPlaceholder)
		}
	}

	return text
}
