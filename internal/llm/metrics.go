package llm

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

const (
	metricsNamespace = "alice"
	metricsSubsystem = "llm"
)

// Metrics holds the LLM request counter. The fallback counter moved to the
// chat module (owner rule D12); alice_llm_requests_total stays here.
type Metrics struct {
	Requests prometheus.Counter
}

// NewMetrics registers the LLM counters with the given registerer. It is the
// module's only constructor (decision D17): the fx graph builds it from the
// app-level Registerer.
func NewMetrics(reg prometheus.Registerer) *Metrics {
	factory := promauto.With(reg)

	return &Metrics{
		Requests: factory.NewCounter(prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Subsystem: metricsSubsystem,
			Name:      "requests_total",
			Help:      "Number of LLM completion attempts",
		}),
	}
}

// IncRequest records one completion attempt.
func (m *Metrics) IncRequest() {
	m.Requests.Inc()
}
