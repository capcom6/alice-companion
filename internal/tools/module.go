package tools

import (
	"github.com/go-core-fx/logger"
	"go.uber.org/fx"
)

// Module wires the tool mechanics service. It has no background work, no
// config section and no metrics: only *Service is resolvable across
// modules, and policy gates stay in the chat module.
func Module() fx.Option {
	return fx.Module(
		"tools",
		logger.WithNamedLogger("tools"),
		fx.Provide(NewService),
	)
}
