package llm

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/shared"
	"go.uber.org/zap"
)

const redactionPlaceholder = "[REDACTED]"

// Service is the module-facing completion facade: it holds the OpenAI SDK
// client, the module counters and the module logger so no other module ever
// holds *Metrics (owner rule D12). The former llm.Client merged into this
// type (decision D15/C3), so alice_llm_requests_total is counted here; a nil
// SDK client means the LLM is not configured and every completion fails
// fast into the fallback path.
type Service struct {
	client  *openai.Client
	config  Config
	metrics *Metrics
	logger  *zap.Logger
}

// NewService builds the service over the given module counters: the SDK
// client is constructed internally from the injected HTTP client while the
// counters come from the private Metrics provider (decision D17). An empty
// API key keeps the process bootable in fallback-only mode.
func NewService(cfg Config, httpClient *http.Client, metrics *Metrics, logger *zap.Logger) *Service {
	return &Service{
		client:  newOpenAIClient(cfg, httpClient, logger),
		config:  cfg,
		metrics: metrics,
		logger:  logger,
	}
}

// Complete requests one chat completion without tools under the configured
// wall-clock timeout.
func (s *Service) Complete(ctx context.Context, messages []Message) (string, error) {
	completion, err := s.CompleteWithTools(ctx, messages, nil)
	if err != nil {
		return "", err
	}

	if strings.TrimSpace(completion.Content) == "" {
		return "", fmt.Errorf("completion unavailable: %w", ErrUnavailable)
	}

	return completion.Content, nil
}

// CompleteWithTools requests one chat completion offering the given function
// tools under the configured wall-clock timeout. The result carries plain
// text, model-requested tool calls, or both; an answer with neither is
// unavailable.
func (s *Service) CompleteWithTools(
	ctx context.Context,
	messages []Message,
	tools []Tool,
) (Completion, error) {
	s.metrics.IncRequest()

	if s.client == nil {
		return Completion{}, fmt.Errorf("completion unavailable: %w", ErrUnavailable)
	}

	callCtx, cancel := context.WithTimeout(ctx, s.config.Timeout)
	defer cancel()

	params := openai.ChatCompletionNewParams{
		Messages:            toMessages(messages),
		Model:               s.config.Model,
		MaxCompletionTokens: param.NewOpt(int64(s.config.MaxTokens)),
	}
	if len(tools) > 0 {
		params.Tools = toTools(tools)
	}

	completion, err := s.client.Chat.Completions.New(callCtx, params)
	// A 200 with a JSON null body decodes to a nil completion and no error.
	if err != nil || completion == nil || len(completion.Choices) == 0 {
		s.logger.Debug("LLM completion failed", zap.String("error", s.errorText(err)))

		return Completion{}, fmt.Errorf("completion unavailable: %w", ErrUnavailable)
	}

	result := Completion{
		Content:   completion.Choices[0].Message.Content,
		ToolCalls: toToolCalls(completion.Choices[0].Message.ToolCalls),
	}
	if result.Content == "" && len(result.ToolCalls) == 0 {
		s.logger.Debug("LLM completion failed", zap.String("error", s.errorText(err)))

		return Completion{}, fmt.Errorf("completion unavailable: %w", ErrUnavailable)
	}

	return result, nil
}

func (s *Service) errorText(err error) string {
	if err == nil {
		return "empty completion"
	}

	return redact(err.Error(), s.config.APIKey)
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

func toTools(tools []Tool) []openai.ChatCompletionToolUnionParam {
	out := make([]openai.ChatCompletionToolUnionParam, 0, len(tools))

	for _, tool := range tools {
		out = append(out, openai.ChatCompletionFunctionTool(shared.FunctionDefinitionParam{
			Name:        tool.Name,
			Description: param.NewOpt(tool.Description),
			Parameters:  shared.FunctionParameters(tool.Parameters),
			Strict:      param.NewOpt(false),
		}))
	}

	return out
}

func toToolCalls(calls []openai.ChatCompletionMessageToolCallUnion) []ToolCall {
	out := make([]ToolCall, 0, len(calls))

	for _, call := range calls {
		if call.Function.Name == "" {
			continue
		}

		out = append(out, ToolCall{
			ID:        call.ID,
			Name:      call.Function.Name,
			Arguments: call.Function.Arguments,
		})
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
