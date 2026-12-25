package iot

import (
	"net/http"

	"github.com/go-core-fx/httpfx"
	"github.com/go-core-fx/logger"
	"go.uber.org/fx"
)

// maxResponseBody caps how much of a platform response is read (1 MiB).
const maxResponseBody = 1 << 20

// Module wires the Yandex Smart Home service: only *Service is resolvable
// across modules; the platform client and snapshot cache are built inside
// NewService while the counters come from the private Metrics provider and
// the body-limited HTTP client from the private factory provider (owner
// rule D12, decision D17).
func Module() fx.Option {
	return fx.Module(
		"iot",
		logger.WithNamedLogger("iot"),
		fx.Provide(NewMetrics, fx.Private),
		fx.Provide(
			func(factory httpfx.Factory) (*http.Client, error) {
				return factory.NewClient(httpfx.WithMaxResponseBody(maxResponseBody))
			},
			fx.Private,
		),
		fx.Provide(NewService),
	)
}
