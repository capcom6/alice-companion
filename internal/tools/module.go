package tools

import (
	"github.com/capcom6/alice-companion/internal/llm"
	"github.com/go-core-fx/logger"
	"go.uber.org/fx"
)

// Module wires the tool mechanics service. It has no background work, no
// config section and no metrics: only *Service is resolvable across
// modules, and policy gates stay in the chat module. The module also
// contributes its tool definition into the fx "tools" group, which
// llm.Service stores at construction (decision D14).
func Module() fx.Option {
	return fx.Module(
		"tools",
		logger.WithNamedLogger("tools"),
		fx.Provide(NewService),
		fx.Provide(fx.Annotate(toolDefinition, fx.ResultTags(`group:"tools"`))),
	)
}

// toolDefinition contributes one group element: the precomputed
// control-device tool. The schema builder yields exactly one tool today;
// if it ever yields more, each tool needs its own group provider.
func toolDefinition(s *Service) llm.Tool {
	return s.Schema()[0]
}
