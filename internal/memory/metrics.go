package memory

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

const (
	metricsNamespace = "alice"
	metricsSubsystem = "memory"
)

// Metrics holds the memory recall counter.
type Metrics struct {
	Hits prometheus.Counter
}

// NewMetrics registers the memory counters with the given registerer. It is
// the module's only constructor (decision D17): the fx graph builds it from
// the app-level Registerer.
func NewMetrics(reg prometheus.Registerer) *Metrics {
	factory := promauto.With(reg)

	return &Metrics{
		Hits: factory.NewCounter(prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Subsystem: metricsSubsystem,
			Name:      "hits_total",
			Help:      "Number of times stored user facts were injected into the prompt",
		}),
	}
}

// IncHit records one injected recall.
func (m *Metrics) IncHit() {
	m.Hits.Inc()
}
