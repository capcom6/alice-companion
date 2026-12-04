package chat_test

import (
	"sync"
	"testing"

	"github.com/capcom6/alice-companion/internal/chat"
	"github.com/capcom6/alice-companion/internal/llm"
	"github.com/stretchr/testify/assert"
)

func TestDialogKeyUsesIdentityOnly(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "u:user-1", chat.DialogKey("user-1", "session-1"))
	assert.Equal(t, "s:session-1", chat.DialogKey("", "session-1"))
	assert.NotEqual(t, chat.DialogKey("user-1", "s1"), chat.DialogKey("app-1", "s1"))
}

func TestDialogStoreIsolatesKeys(t *testing.T) {
	t.Parallel()

	store := chat.NewDialogStore()
	store.Append("u:a", "question-a", "answer-a")
	store.Append("u:b", "question-b", "answer-b")
	store.Append("u:c", "question-c", "answer-c")

	assert.Contains(t, firstContent(store.History("u:a")), "question-a")
	assert.Contains(t, firstContent(store.History("u:b")), "question-b")
	assert.Contains(t, firstContent(store.History("u:c")), "question-c")
	assert.Empty(t, store.History("u:missing"))
}

func TestDialogStoreEvictsOldestAtCapacity(t *testing.T) {
	t.Parallel()

	store := chat.NewDialogStore()
	store.Append("u:oldest", "old", "answer")

	for i := range chat.MaxDialogEntries + 3 {
		key := "u:" + string(rune('a'+i%26)) + itoa(i)
		store.Append(key, "question", "answer")
	}

	assert.Empty(t, store.History("u:oldest"))
}

func TestDialogStoreCapsTurns(t *testing.T) {
	t.Parallel()

	store := chat.NewDialogStore()
	for range chat.MaxDialogTurns * 3 {
		store.Append("u:user", "question", "answer")
	}

	assert.LessOrEqual(t, len(store.History("u:user")), 2*chat.MaxDialogTurns)
}

func TestDialogStoreAppendIsIdempotentBounded(t *testing.T) {
	t.Parallel()

	store := chat.NewDialogStore()
	for range 3 {
		store.Append("u:user", "same", "same")
	}

	assert.LessOrEqual(t, len(store.History("u:user")), 2*chat.MaxDialogTurns)
}

func TestDialogStoreConcurrentAppend(t *testing.T) {
	t.Parallel()

	store := chat.NewDialogStore()
	var wg sync.WaitGroup

	for i := range 16 {
		wg.Add(1)
		go func(_ int) {
			defer wg.Done()
			store.Append("u:shared", "question", "answer")
		}(i)
	}
	wg.Wait()

	assert.NotEmpty(t, store.History("u:shared"))
}

func firstContent(messages []llm.Message) string {
	if len(messages) == 0 {
		return ""
	}

	return messages[0].Content
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}

	out := ""
	for n > 0 {
		out = string(rune('0'+n%10)) + out
		n /= 10
	}

	return out
}
