package chat

import (
	"sync"

	"github.com/capcom6/alice-companion/internal/llm"
)

const (
	// MaxDialogEntries caps the number of short-term dialogs held in memory.
	MaxDialogEntries = 64
	// MaxDialogTurns caps user/assistant pairs retained per dialog.
	MaxDialogTurns = 6

	turnPairSize = 2
)

// DialogStore is a bounded in-memory store keyed only by user or session.
type DialogStore struct {
	mu      sync.Mutex
	entries map[string][]llm.Message
	order   []string
}

// NewDialogStore creates an empty bounded dialog store.
func NewDialogStore() *DialogStore {
	return &DialogStore{
		mu:      sync.Mutex{},
		entries: make(map[string][]llm.Message),
		order:   make([]string, 0),
	}
}

// DialogKey derives a store key from the privileged identity, never from the
// application id. Anonymous turns fall back to the session id.
func DialogKey(userID, sessionID string) string {
	if userID != "" {
		return "u:" + userID
	}

	return "s:" + sessionID
}

// History returns a copy of the bounded turn history for a key.
func (d *DialogStore) History(key string) []llm.Message {
	d.mu.Lock()
	defer d.mu.Unlock()

	return append([]llm.Message(nil), d.entries[key]...)
}

// Append records one user/assistant pair, evicting the oldest key when full.
func (d *DialogStore) Append(key, user, assistant string) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if _, ok := d.entries[key]; !ok {
		d.order = append(d.order, key)
		if len(d.order) > MaxDialogEntries {
			oldest := d.order[0]
			d.order = d.order[1:]
			delete(d.entries, oldest)
		}
		d.entries[key] = make([]llm.Message, 0, turnPairSize*MaxDialogTurns)
	}

	history := d.entries[key]
	history = append(history,
		llm.Message{Role: "user", Content: user},
		llm.Message{Role: "assistant", Content: assistant},
	)
	if len(history) > turnPairSize*MaxDialogTurns {
		history = history[len(history)-turnPairSize*MaxDialogTurns:]
	}
	d.entries[key] = history
}

// ClearUser removes the dialog history stored for a user. Authorized dialogs
// are indexed under the single user-wide key from DialogKey (the session id
// only ever names anonymous keys), so one key removal is the user-wide clear
// that matches memory.Forget semantics.
func (d *DialogStore) ClearUser(userID string) {
	d.mu.Lock()
	defer d.mu.Unlock()

	key := DialogKey(userID, "")
	delete(d.entries, key)

	order := make([]string, 0, len(d.order))
	for _, entry := range d.order {
		if entry != key {
			order = append(order, entry)
		}
	}
	d.order = order
}
