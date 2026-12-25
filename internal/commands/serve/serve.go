package serve

import (
	"context"
	"fmt"

	"github.com/capcom6/alice-companion/internal/cache"
	"github.com/capcom6/alice-companion/internal/chat"
	"github.com/capcom6/alice-companion/internal/config"
	"github.com/capcom6/alice-companion/internal/db"
	"github.com/capcom6/alice-companion/internal/example"
	"github.com/capcom6/alice-companion/internal/iot"
	"github.com/capcom6/alice-companion/internal/llm"
	"github.com/capcom6/alice-companion/internal/memory"
	"github.com/capcom6/alice-companion/internal/server"
	"github.com/capcom6/alice-companion/internal/tools"
	"github.com/go-core-fx/bunfx"
	"github.com/go-core-fx/cachefx"
	"github.com/go-core-fx/fiberfx"
	"github.com/go-core-fx/goosefx"
	"github.com/go-core-fx/healthfx"
	"github.com/go-core-fx/httpfx"
	"github.com/go-core-fx/logger"
	"github.com/go-core-fx/sqlfx"
	"github.com/go-core-fx/validatorfx"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/urfave/cli/v3"
	"go.uber.org/fx"
	"go.uber.org/zap"
)

// Command returns the serve command that starts the full application.
func Command(version healthfx.Version) *cli.Command {
	return &cli.Command{
		Name:  "serve",
		Usage: "Start the HTTP server and all services",
		Action: func(ctx context.Context, _ *cli.Command) error {
			return run(ctx, version)
		},
	}
}

func run(ctx context.Context, version healthfx.Version) error {
	app := fx.New(options(version)...)

	startCtx, cancelStart := context.WithTimeout(ctx, app.StartTimeout())
	defer cancelStart()

	if err := app.Start(startCtx); err != nil {
		return fmt.Errorf("start: %w", err)
	}

	select {
	case <-ctx.Done():
	case <-app.Done():
	}

	stopCtx, cancelStop := context.WithTimeout(context.Background(), app.StopTimeout())
	defer cancelStop()

	if err := app.Stop(stopCtx); err != nil {
		return fmt.Errorf("failed to stop app: %w", err)
	}

	return nil
}

func options(version healthfx.Version) []fx.Option {
	return []fx.Option{
		// CORE MODULES
		logger.Module(),
		logger.WithFxDefaultLogger(),
		// badgerfx.Module(),
		bunfx.Module(),
		cachefx.Module(cachefx.WithSweeper()),
		fiberfx.Module(),
		// gocqlfx.Module(),
		// gocqlxfx.Module(),
		goosefx.Module(),
		// gormfx.Module(),
		healthfx.Module(),
		httpfx.Module(),
		// openaifx.Module(),
		// openrouterfx.Module(),
		// redisfx.Module(),
		sqlfx.Module(),
		// sqlxfx.Module(),
		validatorfx.Module(),
		// watermillfx.Module(),
		//
		// APP MODULES
		config.Module(),
		cache.Module(),
		db.Module(),
		server.Module(),
		// App-level Registerer every module Metrics provider resolves from
		// (decision D17).
		fx.Provide(func() prometheus.Registerer { return prometheus.DefaultRegisterer }),
		//
		// BUSINESS MODULES
		fx.Supply(version),
		example.Module(true),
		llm.Module(),
		memory.Module(),
		chat.Module(),
		iot.Module(),
		tools.Module(),

		fx.Invoke(func(lc fx.Lifecycle, logger *zap.Logger) {
			lc.Append(fx.Hook{
				OnStart: func(_ context.Context) error {
					logger.Info("app started")
					return nil
				},
				OnStop: func(_ context.Context) error {
					logger.Info("app stopped")
					return nil
				},
			})
		}),
	}
}
