package chat_test

import (
	"testing"

	"github.com/capcom6/alice-companion/internal/chat"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestChatMetricsRegisterHistoricalFQNames pins the counter equivalence for
// the D12 move: the fallback and denial counters chat now owns must register
// under the exact fully-qualified names the /metrics endpoint always exposed.
func TestChatMetricsRegisterHistoricalFQNames(t *testing.T) {
	t.Parallel()

	reg := prometheus.NewRegistry()
	metrics := chat.NewMetricsWith(reg)
	metrics.IncFallback()
	metrics.IncDenied()

	families, err := reg.Gather()
	require.NoError(t, err)

	names := make([]string, 0, len(families))
	for _, family := range families {
		names = append(names, family.GetName())
	}
	assert.Contains(t, names, "alice_llm_fallback_total")
	assert.Contains(t, names, "alice_iot_action_denied_total")
}
