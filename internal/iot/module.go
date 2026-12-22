package iot

import (
	"github.com/go-core-fx/logger"
	"go.uber.org/fx"
)

// Module wires the Yandex Smart Home service: only *Service is resolvable
// across modules; the client, counters and snapshot cache are built inside
// NewService (owner rule D12).
func Module() fx.Option {
	return fx.Module(
		"iot",
		logger.WithNamedLogger("iot"),
		fx.Provide(NewService),
	)
}
