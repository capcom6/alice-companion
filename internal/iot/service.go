package iot

import (
	"context"
	"net/http"

	"go.uber.org/zap"
)

// Service is the module-facing facade over the platform client, its counters
// and the short-TTL snapshot cache: no other module ever holds *Client or
// *Metrics (owner rule D12). alice_iot_actions_total stays counted inside
// this module's client.
type Service struct {
	client    *Client
	snapshots *snapshotCache
}

// NewService builds the service over the given module counters: the platform
// client and snapshot cache are constructed internally while the counters
// come from the private Metrics provider (decision D17).
func NewService(cfg Config, httpClient *http.Client, metrics *Metrics, logger *zap.Logger) *Service {
	return &Service{
		client:    NewClient(cfg, httpClient, metrics, logger),
		snapshots: newSnapshotCache(snapshotTTL),
	}
}

// Snapshot returns the user's devices and scenarios, serving a fresh cached
// copy while the TTL holds and fetching through the client otherwise.
func (s *Service) Snapshot(ctx context.Context) (Snapshot, error) {
	return s.snapshots.get(ctx, s.client)
}

// ExecuteAction posts device actions to POST /v1.0/devices/actions and
// returns one result per step.
func (s *Service) ExecuteAction(ctx context.Context, request ActionRequest) ([]ActionResult, error) {
	return s.client.ExecuteAction(ctx, request)
}

// RunScenario starts a scenario; success is the platform status "ok" with no
// per-device results.
func (s *Service) RunScenario(ctx context.Context, scenarioID string) error {
	return s.client.RunScenario(ctx, scenarioID)
}
