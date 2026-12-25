package iot

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

const (
	metricsNamespace = "alice"
	metricsSubsystem = "iot"
)

// Metrics holds the IoT action counter. The denial counter moved to the
// chat module (owner rule D12); alice_iot_actions_total stays here.
type Metrics struct {
	Actions prometheus.Counter
}

// NewMetrics registers the IoT counters with the given registerer. It is the
// module's only constructor (decision D17): the fx graph builds it from the
// app-level Registerer.
func NewMetrics(reg prometheus.Registerer) *Metrics {
	factory := promauto.With(reg)

	return &Metrics{
		Actions: factory.NewCounter(prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Subsystem: metricsSubsystem,
			Name:      "actions_total",
			Help:      "Number of IoT device action and scenario execution requests",
		}),
	}
}

// IncAction records one device action or scenario execution attempt.
func (m *Metrics) IncAction() {
	m.Actions.Inc()
}
