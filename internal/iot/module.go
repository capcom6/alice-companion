package iot

import (
	"github.com/go-core-fx/logger"
	"go.uber.org/fx"
)

// Module wires the Yandex Smart Home service: only *Service is resolvable
// across modules; the platform client and snapshot cache are built inside
// NewService while the counters come from the private Metrics provider
// (owner rule D12, decision D17).
func Module() fx.Option {
	return fx.Module(
		"iot",
		logger.WithNamedLogger("iot"),
		fx.Provide(NewMetrics, fx.Private),
		fx.Provide(NewService),
	)
}
