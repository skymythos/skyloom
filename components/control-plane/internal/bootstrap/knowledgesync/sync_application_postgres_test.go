package knowledgesync

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresKnowledgeSyncApplicationAPILifecycle(t *testing.T) {
	t.Parallel()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	tasks, err := documentsync.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = tasks.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	bases, err := knowledge.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = bases.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	testKnowledgeSyncApplicationAPILifecycle(t, newKnowledgeSyncApplicationFixtureWithRepositories(t, tasks, bases))
}
