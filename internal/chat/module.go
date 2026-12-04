package chat

import (
	"github.com/go-core-fx/logger"
	"go.uber.org/fx"
)

// Module wires the chat pipeline. It has no background work.
func Module() fx.Option {
	return fx.Module(
		"chat",
		logger.WithNamedLogger("chat"),
		fx.Provide(func() Config {
			return Config{Deadline: DefaultServiceDeadline}
		}),
		fx.Provide(NewDialogStore, fx.Private),
		fx.Provide(New),
	)
}
