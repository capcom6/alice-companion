package llm

import (
	"context"
	"net/http"

	"github.com/prometheus/client_golang/prometheus"
	"go.uber.org/zap"
)

// Service is the module-facing completion facade: it wraps the internal
// client and its counters so no other module ever holds *Client or *Metrics
// (owner rule D12). alice_llm_requests_total stays counted inside this
// module's client.
type Service struct {
	client *Client
}

// NewService builds the production service over the default registerer,
// constructing the SDK client and counters internally.
func NewService(cfg Config, httpClient *http.Client, logger *zap.Logger) *Service {
	return NewServiceWithRegisterer(prometheus.DefaultRegisterer, cfg, httpClient, logger)
}

// NewServiceWithRegisterer builds the service with an explicit registerer so
// tests can gather the module counters without touching the default registry.
func NewServiceWithRegisterer(
	reg prometheus.Registerer,
	cfg Config,
	httpClient *http.Client,
	logger *zap.Logger,
) *Service {
	return &Service{
		client: NewClient(cfg, newOpenAIClient(cfg, httpClient, logger), NewMetricsWith(reg), logger),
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
