package iot

import (
	"context"
	"errors"
	"net/http"

	restkit "github.com/capcom6/go-restkit"
	"go.uber.org/zap"
)

// Service is the module-facing facade over the platform client, its counters
// and the short-TTL snapshot cache: no other module ever holds *Client or
// *Metrics (owner rule D12). It also owns every request log line and
// alice_iot_actions_total: the platform client itself carries neither
// logger nor metrics (decision D15/C1).
type Service struct {
	client    *Client
	snapshots *snapshotCache
	metrics   *Metrics
	logger    *zap.Logger
	config    Config
}

// NewService builds the service over the given module counters and logger:
// the platform client and snapshot cache are constructed internally while
// the counters come from the private Metrics provider (decision D17).
func NewService(cfg Config, httpClient *http.Client, metrics *Metrics, logger *zap.Logger) *Service {
	if cfg.Token == "" {
		logger.Info("IoT disabled: no token configured")
	}

	return &Service{
		client:    NewClient(cfg, httpClient),
		snapshots: newSnapshotCache(snapshotTTL),
		metrics:   metrics,
		logger:    logger,
		config:    cfg,
	}
}

// Snapshot returns the user's devices and scenarios, serving a fresh cached
// copy while the TTL holds and fetching through the client otherwise.
func (s *Service) Snapshot(ctx context.Context) (Snapshot, error) {
	snapshot, meta, err := s.snapshots.get(ctx, s.client)
	s.logCall(meta, err)

	return snapshot, err
}

// ExecuteAction posts device actions to POST /v1.0/devices/actions and
// returns one result per step.
func (s *Service) ExecuteAction(ctx context.Context, request ActionRequest) ([]ActionResult, error) {
	s.metrics.IncAction()

	results, meta, err := s.client.executeAction(ctx, request)
	s.logCall(meta, err)

	return results, err
}

// RunScenario starts a scenario; success is the platform status "ok" with no
// per-device results.
func (s *Service) RunScenario(ctx context.Context, scenarioID string) error {
	s.metrics.IncAction()

	meta, err := s.client.runScenario(ctx, scenarioID)
	s.logCall(meta, err)

	return err
}

// logCall mirrors one platform call in the module log. The client stays
// silent (decision D15/C1); every message and field below is the pre-D15
// set, relocated unchanged.
func (s *Service) logCall(meta callMeta, err error) {
	switch {
	case err == nil || isScenarioVerdict(err, meta):
		s.logSucceeded(meta)
	case errors.Is(err, ErrTimeout):
		s.logger.Info("IoT request timed out", zap.Duration("timeout", s.config.Timeout))
	case meta.Status != 0:
		s.logger.Info("IoT request failed",
			zap.Int("status", meta.Status),
			zap.String("request_id", meta.RequestID),
			zap.String("message", redact(meta.Message, s.config.Token)))
	case errors.Is(err, ErrRequestFailed) && !restkit.IsInternalError(err):
		s.logger.Info("IoT transport failure", zap.String("error", redact(err.Error(), s.config.Token)))
	default:
		// The client's own response-decode failure and restkit's internal
		// decode errors both belong on the decode line.
		s.logger.Info("IoT response decode failed",
			zap.String("request_id", meta.RequestID),
			zap.String("error", redact(err.Error(), s.config.Token)))
	}
}

// logSucceeded emits the success line for one real platform call; a cache
// hit carries no per-call metadata and stays silent, as it did when only
// the client logged.
func (s *Service) logSucceeded(meta callMeta) {
	if meta.RequestID != "" {
		s.logger.Debug("IoT request succeeded", zap.String("request_id", meta.RequestID))
	}
}

// isScenarioVerdict reports the pre-D15 shape of a failed 2xx scenario body
// check: the request itself succeeded and only the body verdict failed
// afterwards, which the old flow logged as a success line only.
func isScenarioVerdict(err error, meta callMeta) bool {
	return meta.Status == 0 && meta.RequestID != "" && errors.Is(err, ErrRequestFailed)
}
