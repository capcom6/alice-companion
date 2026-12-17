package chat_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/capcom6/alice-companion/internal/chat"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUserLocksRemovesIdleEntry(t *testing.T) {
	t.Parallel()

	locks := chat.NewUserLocks()
	unlock, acquired := locks.Acquire(context.Background(), "u:1")
	require.True(t, acquired)
	require.Equal(t, 1, locks.EntryCount())

	unlock()
	assert.Zero(t, locks.EntryCount(), "an idle key must not leave an entry behind")
}

func TestUserLocksWaiterSharesSemaphoreEntry(t *testing.T) {
	t.Parallel()

	locks := chat.NewUserLocks()
	unlock, acquired := locks.Acquire(context.Background(), "u:1")
	require.True(t, acquired)

	waiting := make(chan struct{})
	acquired2 := make(chan bool, 1)
	go func() {
		close(waiting)
		unlock2, ok := locks.Acquire(context.Background(), "u:1")
		if ok {
			unlock2()
		}
		acquired2 <- ok
	}()

	<-waiting
	require.Eventually(t, func() bool {
		return locks.Refs("u:1") == 2
	}, time.Second, 5*time.Millisecond, "the waiter must register on the held entry")

	unlock()
	require.True(t, <-acquired2)
	assert.Zero(t, locks.EntryCount(), "the entry must go once the waiter is done too")
}

func TestUserLocksDropsEntryOnCanceledWait(t *testing.T) {
	t.Parallel()

	locks := chat.NewUserLocks()
	unlock, acquired := locks.Acquire(context.Background(), "u:1")
	require.True(t, acquired)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	unlock2, acquired2 := locks.Acquire(ctx, "u:1")
	assert.False(t, acquired2)
	assert.Nil(t, unlock2, "a canceled wait must not hand out a release function")

	assert.Equal(t, 1, locks.Refs("u:1"), "the holder still owns the entry")

	unlock()
	assert.Zero(t, locks.EntryCount())
}

func TestUserLocksSerializesSameKey(t *testing.T) {
	t.Parallel()

	locks := chat.NewUserLocks()

	var mu sync.Mutex
	holders, maxHolders := 0, 0

	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			unlock, ok := locks.Acquire(context.Background(), "u:1")
			if !assert.True(t, ok) {
				return
			}

			mu.Lock()
			holders++
			if holders > maxHolders {
				maxHolders = holders
			}
			mu.Unlock()

			time.Sleep(time.Millisecond)

			mu.Lock()
			holders--
			mu.Unlock()
			unlock()
		})
	}
	wg.Wait()

	assert.Equal(t, 1, maxHolders, "only one holder may run for a key at a time")
	assert.Zero(t, locks.EntryCount(), "all entries must be gone after the last release")
}
