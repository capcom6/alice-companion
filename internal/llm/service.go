package llm

import (
	"context"
	"net/http"

	"go.uber.org/zap"
)

// Service is the module-facing completion facade: it wraps the internal
// client and its counters so no other module ever holds *Client or *Metrics
// (owner rule D12). alice_llm_requests_total stays counted inside this
// module's client.
type Service struct {
	client *Client
}

// NewService builds the service over the given module counters: the SDK
// client is constructed internally while the counters come from the private
// Metrics provider (decision D17).
func NewService(cfg Config, httpClient *http.Client, metrics *Metrics, logger *zap.Logger) *Service {
	return &Service{
		client: NewClient(cfg, newOpenAIClient(cfg, httpClient, logger), metrics, logger),
	}
}

// Complete requests one chat completion without tools under the configured
// wall-clock timeout.
func (s *Service) Complete(ctx context.Context, messages []Message) (string, error) {
	return s.client.Complete(ctx, messages)
}

// CompleteWithTools requests one chat completion offering the given function
// tools under the configured wall-clock timeout.
func (s *Service) CompleteWithTools(
	ctx context.Context,
	messages []Message,
	tools []Tool,
) (Completion, error) {
	return s.client.CompleteWithTools(ctx, messages, tools)
}
