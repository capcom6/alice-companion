package llm

import (
	"net/http"

	"github.com/go-core-fx/logger"
	"github.com/go-core-fx/openaifx"
	"github.com/openai/openai-go/v3"
	"go.uber.org/fx"
	"go.uber.org/zap"
)

// newOpenAIClient provides the SDK client from the injected config and HTTP client.
// An empty API key yields a nil client so the app boots in fallback-only mode.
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

// Module wires the concrete LLM client and its counters for direct consumption.
func Module() fx.Option {
	return fx.Module(
		"llm",
		logger.WithNamedLogger("llm"),
		fx.Provide(NewMetrics),
		fx.Provide(newOpenAIClient, fx.Private),
		fx.Provide(NewClient),
	)
}
