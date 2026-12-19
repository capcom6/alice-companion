package memory

import (
	"github.com/go-core-fx/logger"
	"go.uber.org/fx"
)

// Module wires the cross-session memory layer. It has no background work and
// no tunables, so no config section is mapped for it.
func Module() fx.Option {
	return fx.Module(
		"memory",
		logger.WithNamedLogger("memory"),
		fx.Provide(NewMetrics, fx.Private),
		fx.Provide(NewRepository, fx.Private),
		fx.Provide(New),
	)
}
