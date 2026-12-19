package memory

import "github.com/uptrace/bun"

// factModel is the storage row for one explicit user fact.
type factModel struct {
	bun.BaseModel `bun:"table:memory_facts,alias:mf"`

	ID     int64  `bun:",pk,autoincrement"`
	UserID string `bun:"user_id,notnull"`
	Fact   string `bun:"fact,notnull"`
}

// turnModel is the storage row for one persisted dialog turn.
type turnModel struct {
	bun.BaseModel `bun:"table:memory_turns,alias:mt"`

	ID        int64  `bun:",pk,autoincrement"`
	UserID    string `bun:"user_id,notnull"`
	Utterance string `bun:"utterance,notnull"`
	Reply     string `bun:"reply,notnull"`
}
