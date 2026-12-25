package chat

import (
	"github.com/go-core-fx/logger"
	"go.uber.org/fx"
)

// Module wires the chat pipeline. It has no background work. Config is
// provided by the config module, the single owner of module configs.
func Module() fx.Option {
	return fx.Module(
		"chat",
		logger.WithNamedLogger("chat"),
		fx.Provide(NewMetrics, fx.Private),
		fx.Provide(NewDialogStore, fx.Private),
		fx.Provide(New),
	)
}
