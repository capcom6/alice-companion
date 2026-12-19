package memory

import "context"

// MaxRecallFacts caps how many stored facts are injected into one prompt.
const MaxRecallFacts = 10

// MaxTurnHistory caps the persisted turn history retained per user.
const MaxTurnHistory = 24

// Service is the cross-session memory layer: explicit facts and bounded turn
// history over the SQLite repository, counting every injected recall.
type Service struct {
	store   *Repository
	metrics *Metrics
}

// New creates the memory service.
func New(store *Repository, metrics *Metrics) *Service {
	return &Service{store: store, metrics: metrics}
}

// Remember persists one explicit fact for the user.
func (s *Service) Remember(ctx context.Context, userID, fact string) error {
	return s.store.Remember(ctx, userID, fact)
}

// Recall returns the user's most recent facts and counts a hit whenever at
// least one fact is available for injection.
func (s *Service) Recall(ctx context.Context, userID string) ([]string, error) {
	facts, err := s.store.Recall(ctx, userID)
	if err != nil {
		return nil, err
	}

	if len(facts) > 0 {
		s.metrics.IncHit()
	}

	return facts, nil
}

// Forget deletes every fact and turn stored for the user.
func (s *Service) Forget(ctx context.Context, userID string) error {
	return s.store.Forget(ctx, userID)
}

// AppendTurn records one dialog turn in the bounded cross-session history.
func (s *Service) AppendTurn(ctx context.Context, userID, utterance, reply string) error {
	return s.store.AppendTurn(ctx, userID, utterance, reply)
}
