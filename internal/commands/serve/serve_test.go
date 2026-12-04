package serve_test

import (
	"testing"

	"github.com/capcom6/alice-companion/internal/commands/serve"
	"github.com/go-core-fx/healthfx"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
)

func TestServeGraphValidates(t *testing.T) {
	t.Parallel()

	version := healthfx.Version{
		Version:   "0.0.0",
		ReleaseID: 0,
		BuildDate: "",
		GitCommit: "",
		GoVersion: "",
	}

	require.NoError(t, fx.ValidateApp(serve.Options(version)...))
}
