package llm

import (
	"net/http"

	"github.com/go-core-fx/logger"
	"github.com/go-core-fx/openaifx"
	"github.com/openai/openai-go/v3"
	"go.uber.org/fx"
	"go.uber.org/zap"
)

// newOpenAIClient builds the SDK client from the injected config and HTTP
// client. An empty API key yields a nil client so the app boots in
// fallback-only mode.
func newOpenAIClient(config Config, httpClient *http.Client, logger *zap.Logger) *openai.Client {
	if config.APIKey == "" {
		logger.Info("LLM disabled: no API key configured")

		return nil
	}

	client, err := openaifx.New(openaifx.Config{
		APIKey:     config.APIKey,
		BaseURL:    config.BaseURL,
		HTTPClient: httpClient,
	})
	if err != nil {
		logger.Warn("LLM client unavailable", zap.String("error", redact(err.Error(), config.APIKey)))

		return nil
	}

	return client
}

// Module wires the completion service: only *Service is resolvable across
// modules; the SDK client and counters are built inside NewService (owner
// rule D12).
func Module() fx.Option {
	return fx.Module(
		"llm",
		logger.WithNamedLogger("llm"),
		fx.Provide(NewService),
	)
}
