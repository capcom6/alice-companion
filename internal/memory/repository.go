package memory

import (
	"context"
	"fmt"
	"slices"

	"github.com/uptrace/bun"
)

// userCond matches a memory row by its privileged identity (D2: user id only,
// never the application id).
const userCond = "user_id = ?"

// Repository persists explicit facts and turn history keyed by user id.
type Repository struct {
	db *bun.DB
}

// NewRepository creates the memory repository over the shared bun handle.
func NewRepository(db *bun.DB) *Repository {
	return &Repository{db: db}
}

// Remember stores one explicit fact for the user.
func (r *Repository) Remember(ctx context.Context, userID, fact string) error {
	_, err := r.db.NewInsert().Model(&factModel{
		BaseModel: bun.BaseModel{},
		ID:        0,
		UserID:    userID,
		Fact:      fact,
	}).Exec(ctx)
	if err != nil {
		return fmt.Errorf("remember fact: %w", err)
	}

	return nil
}

// Recall returns the most recent facts for the user, capped at MaxRecallFacts
// and ordered oldest first.
func (r *Repository) Recall(ctx context.Context, userID string) ([]string, error) {
	var rows []factModel

	if err := r.db.NewSelect().Model(&rows).
		Where(userCond, userID).
		Order("id DESC").
		Limit(MaxRecallFacts).
		Scan(ctx); err != nil {
		return nil, fmt.Errorf("recall facts: %w", err)
	}

	facts := make([]string, 0, len(rows))
	for _, row := range slices.Backward(rows) {
		facts = append(facts, row.Fact)
	}

	return facts, nil
}

// Forget deletes every fact and turn stored for the user in one transaction,
// so a partial forget is impossible.
func (r *Repository) Forget(ctx context.Context, userID string) error {
	err := r.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.NewDelete().Model((*factModel)(nil)).
			Where(userCond, userID).Exec(ctx); err != nil {
			return fmt.Errorf("forget facts: %w", err)
		}

		if _, err := tx.NewDelete().Model((*turnModel)(nil)).
			Where(userCond, userID).Exec(ctx); err != nil {
			return fmt.Errorf("forget turns: %w", err)
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("forget: %w", err)
	}

	return nil
}

// AppendTurn records one dialog turn and purges the user's history beyond
// MaxTurnHistory, keeping the newest turns. Insert and purge share one
// transaction so the bound can never be observed half-applied.
func (r *Repository) AppendTurn(ctx context.Context, userID, utterance, reply string) error {
	err := r.db.RunInTx(ctx, nil, func(ctx context.Context, tx bun.Tx) error {
		if _, err := tx.NewInsert().Model(&turnModel{
			BaseModel: bun.BaseModel{},
			ID:        0,
			UserID:    userID,
			Utterance: utterance,
			Reply:     reply,
		}).Exec(ctx); err != nil {
			return fmt.Errorf("insert turn: %w", err)
		}

		if _, err := tx.NewRaw(
			"DELETE FROM memory_turns WHERE user_id = ? AND id NOT IN "+
				"(SELECT id FROM memory_turns WHERE user_id = ? ORDER BY id DESC LIMIT ?)",
			userID, userID, MaxTurnHistory,
		).Exec(ctx); err != nil {
			return fmt.Errorf("purge turn history: %w", err)
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("append turn: %w", err)
	}

	return nil
}
