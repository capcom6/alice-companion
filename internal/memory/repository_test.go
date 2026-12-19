package memory_test

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/capcom6/alice-companion/internal/db/migrations"
	"github.com/capcom6/alice-companion/internal/memory"
	"github.com/go-core-fx/goosefx"
	"github.com/go-core-fx/sqlfx"
	"github.com/pressly/goose/v3/database"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/uptrace/bun"
	"github.com/uptrace/bun/dialect/sqlitedialect"

	_ "modernc.org/sqlite" // required: registers the pure-Go "sqlite" database/sql driver
)

const memoryDSN = "sqlite://:memory:"

// openMigratedDB opens a SQLite database through the same sqlfx path as
// production and applies the embedded goose migrations.
func openMigratedDB(t *testing.T, dsn string) *bun.DB {
	t.Helper()

	sqlDB, err := sqlfx.New(sqlfx.Config{
		URL:             dsn,
		ConnMaxIdleTime: 0,
		ConnMaxLifetime: 0,
		MaxOpenConns:    1,
		MaxIdleConns:    1,
	})
	require.NoError(t, err)

	provider, err := goosefx.NewProvider(sqlDB, goosefx.Storage(migrations.FS), database.DialectSQLite3)
	require.NoError(t, err)
	_, err = provider.Up(context.Background())
	require.NoError(t, err)

	bunDB := bun.NewDB(sqlDB, sqlitedialect.New())
	t.Cleanup(func() { _ = bunDB.Close() })

	return bunDB
}

// newTestService builds a memory service with its own metrics registry over a
// freshly migrated database.
func newTestService(t *testing.T, dsn string) (*bun.DB, *memory.Service, *memory.Metrics) {
	t.Helper()

	bunDB := openMigratedDB(t, dsn)
	metrics := memory.NewMetricsWith(prometheus.NewRegistry())
	service := memory.New(memory.NewRepository(bunDB), metrics)

	return bunDB, service, metrics
}

// countFacts counts stored fact rows for a user with raw SQL: a non-domain
// invariant the repository itself must satisfy.
func countFacts(t *testing.T, bunDB *bun.DB, userID string) int {
	t.Helper()

	var count int
	err := bunDB.NewSelect().
		Table("memory_facts").
		ColumnExpr("count(*)").
		Where("user_id = ?", userID).
		Scan(context.Background(), &count)
	require.NoError(t, err)

	return count
}

// countTurns counts stored turn rows for a user with raw SQL.
func countTurns(t *testing.T, bunDB *bun.DB, userID string) int {
	t.Helper()

	var count int
	err := bunDB.NewSelect().
		Table("memory_turns").
		ColumnExpr("count(*)").
		Where("user_id = ?", userID).
		Scan(context.Background(), &count)
	require.NoError(t, err)

	return count
}

func TestMigrationCreatesMemoryTables(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	bunDB := openMigratedDB(t, "sqlite://"+filepath.Join(t.TempDir(), "memory.db"))

	for _, table := range []string{"memory_facts", "memory_turns"} {
		var name string
		err := bunDB.NewSelect().
			Table("sqlite_master").
			ColumnExpr("name").
			Where("type = ? AND name = ?", "table", table).
			Scan(ctx, &name)
		require.NoError(t, err, table)
		require.Equal(t, table, name)
	}
}

func TestRememberPersistsAndRecallReturnsFact(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	bunDB, service, _ := newTestService(t, memoryDSN)

	require.NoError(t, service.Remember(ctx, "user-1", "любит кофе"))

	facts, err := service.Recall(ctx, "user-1")
	require.NoError(t, err)
	require.Equal(t, []string{"любит кофе"}, facts)
	assert.Equal(t, 1, countFacts(t, bunDB, "user-1"))
}

func TestRecallSurvivesRepositoryRestart(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dsn := "sqlite://" + filepath.Join(t.TempDir(), "restart.db")

	bunDB, service, _ := newTestService(t, dsn)
	require.NoError(t, service.Remember(ctx, "user-1", "имя Аня"))
	require.NoError(t, bunDB.Close())

	_, restarted, _ := newTestService(t, dsn)

	facts, err := restarted.Recall(ctx, "user-1")
	require.NoError(t, err)
	require.Equal(t, []string{"имя Аня"}, facts)
}

func TestCrossUserIsolation(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	_, service, _ := newTestService(t, memoryDSN)

	require.NoError(t, service.Remember(ctx, "user-a", "факт пользователя А"))

	factsB, err := service.Recall(ctx, "user-b")
	require.NoError(t, err)
	assert.Empty(t, factsB)

	factsA, err := service.Recall(ctx, "user-a")
	require.NoError(t, err)
	require.Equal(t, []string{"факт пользователя А"}, factsA)
}

func TestRecallCapsAtMaxFacts(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	_, service, _ := newTestService(t, memoryDSN)

	extraFacts := 3
	for i := range memory.MaxRecallFacts + extraFacts {
		require.NoError(t, service.Remember(ctx, "user-1", fmt.Sprintf("факт %d", i)))
	}

	facts, err := service.Recall(ctx, "user-1")
	require.NoError(t, err)
	require.Len(t, facts, memory.MaxRecallFacts)
	assert.Equal(t, fmt.Sprintf("факт %d", memory.MaxRecallFacts+extraFacts-1), facts[len(facts)-1])
}

func TestAppendTurnPurgesBoundedHistory(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	bunDB, service, _ := newTestService(t, memoryDSN)

	extraTurns := 3
	total := memory.MaxTurnHistory + extraTurns
	for i := range total {
		require.NoError(t, service.AppendTurn(ctx, "user-1", fmt.Sprintf("utterance-%d", i), "reply"))
	}

	assert.Equal(t, memory.MaxTurnHistory, countTurns(t, bunDB, "user-1"))

	var oldest int
	err := bunDB.NewSelect().
		Table("memory_turns").
		ColumnExpr("count(*)").
		Where("user_id = ? AND utterance = ?", "user-1", "utterance-0").
		Scan(ctx, &oldest)
	require.NoError(t, err)
	assert.Zero(t, oldest, "the oldest turn must be purged")

	var newest int
	err = bunDB.NewSelect().
		Table("memory_turns").
		ColumnExpr("count(*)").
		Where("user_id = ? AND utterance = ?", "user-1", fmt.Sprintf("utterance-%d", total-1)).
		Scan(ctx, &newest)
	require.NoError(t, err)
	assert.Equal(t, 1, newest, "the newest turn must be retained")
}

func TestForgetClearsFactsAndTurns(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	bunDB, service, _ := newTestService(t, memoryDSN)

	require.NoError(t, service.Remember(ctx, "user-1", "факт один"))
	require.NoError(t, service.Remember(ctx, "user-1", "факт два"))
	require.NoError(t, service.Remember(ctx, "user-2", "чужой факт"))
	require.NoError(t, service.AppendTurn(ctx, "user-1", "вопрос", "ответ"))

	require.NoError(t, service.Forget(ctx, "user-1"))

	assert.Zero(t, countFacts(t, bunDB, "user-1"))
	assert.Zero(t, countTurns(t, bunDB, "user-1"))
	assert.Equal(t, 1, countFacts(t, bunDB, "user-2"))

	facts, err := service.Recall(ctx, "user-1")
	require.NoError(t, err)
	assert.Empty(t, facts)
}

func TestRememberFailsOnClosedDatabase(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	bunDB, service, _ := newTestService(t, memoryDSN)
	require.NoError(t, bunDB.Close())

	require.Error(t, service.Remember(ctx, "user-1", "факт"))
	require.Error(t, service.AppendTurn(ctx, "user-1", "вопрос", "ответ"))
}

func TestRecallIncrementsMemoryHits(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	_, service, metrics := newTestService(t, memoryDSN)

	facts, err := service.Recall(ctx, "user-empty")
	require.NoError(t, err)
	assert.Empty(t, facts)
	assert.InDelta(t, 0.0, testutil.ToFloat64(metrics.Hits), 0.001)

	require.NoError(t, service.Remember(ctx, "user-1", "факт"))

	_, err = service.Recall(ctx, "user-1")
	require.NoError(t, err)
	assert.InDelta(t, 1.0, testutil.ToFloat64(metrics.Hits), 0.001)

	_, err = service.Recall(ctx, "user-1")
	require.NoError(t, err)
	assert.InDelta(t, 2.0, testutil.ToFloat64(metrics.Hits), 0.001)
}
