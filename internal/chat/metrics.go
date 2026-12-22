package chat

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

const (
	metricsNamespace = "alice"
	// metricsSubsystemLLM keeps the historical alice_llm_* family for the
	// fallback counter even though chat now owns it (owner rule D12).
	metricsSubsystemLLM = "llm"
	// metricsSubsystemIoT keeps the historical alice_iot_* family for the
	// denial counter even though chat now owns it (owner rule D12).
	metricsSubsystemIoT = "iot"
)

// Metrics holds the chat-owned fallback and IoT denial counters. Both moved
// here from the llm and iot modules so no module exposes its Metrics across
// package boundaries; the wire names stay byte-identical.
type Metrics struct {
	Fallbacks prometheus.Counter
	Denied    prometheus.Counter
}

// NewMetrics registers the chat counters with the default registerer.
func NewMetrics() *Metrics {
	return NewMetricsWith(prometheus.DefaultRegisterer)
}

// NewMetricsWith registers the chat counters with the given registerer.
func NewMetricsWith(reg prometheus.Registerer) *Metrics {
	factory := promauto.With(reg)

	return &Metrics{
		Fallbacks: factory.NewCounter(prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Subsystem: metricsSubsystemLLM,
			Name:      "fallback_total",
			Help:      "Number of answers served by the instant fallback",
		}),
		Denied: factory.NewCounter(prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Subsystem: metricsSubsystemIoT,
			Name:      "action_denied_total",
			Help:      "Number of turns denied IoT tool access: anonymous turns and turns outside the user allowlist",
		}),
	}
}

// IncFallback records one instant fallback answer.
func (m *Metrics) IncFallback() {
	m.Fallbacks.Inc()
}

// IncDenied records one turn denied IoT tool access.
func (m *Metrics) IncDenied() {
	m.Denied.Inc()
}
