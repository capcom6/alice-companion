package llm

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

const (
	metricsNamespace = "alice"
	metricsSubsystem = "llm"
)

// Metrics holds the LLM request and fallback counters.
type Metrics struct {
	Requests  prometheus.Counter
	Fallbacks prometheus.Counter
}

// NewMetrics registers the LLM counters with the default registerer.
func NewMetrics() *Metrics {
	return NewMetricsWith(prometheus.DefaultRegisterer)
}

// NewMetricsWith registers the LLM counters with the given registerer.
func NewMetricsWith(reg prometheus.Registerer) *Metrics {
	factory := promauto.With(reg)

	return &Metrics{
		Requests: factory.NewCounter(prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Subsystem: metricsSubsystem,
			Name:      "requests_total",
			Help:      "Number of LLM completion attempts",
		}),
		Fallbacks: factory.NewCounter(prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Subsystem: metricsSubsystem,
			Name:      "fallback_total",
			Help:      "Number of answers served by the instant fallback",
		}),
	}
}

// IncRequest records one completion attempt.
func (m *Metrics) IncRequest() {
	m.Requests.Inc()
}

// IncFallback records one instant fallback answer.
func (m *Metrics) IncFallback() {
	m.Fallbacks.Inc()
}
