package documentsync_test

import (
	"context"
	"testing"
	"time"

	documentsync "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge/sync"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func taskPostgres(t *testing.T, maxConnections int32) (*documentsync.PostgresRepository, *pgxpool.Pool) {
	t.Helper()
	configuration, err := pgxpool.ParseConfig(pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	configuration.MaxConns = maxConnections
	pool, err := pgxpool.NewWithConfig(t.Context(), configuration)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, err := documentsync.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return repository, pool
}

func TestTaskPostgresScopesAndMinimalPoolWrites(t *testing.T) {
	repository, pool := taskPostgres(t, 2)
	root := saveTaskRoot(t, repository, "task")
	provider := &changingContentProvider{page: documentsync.ProviderPage{Documents: []documentsync.ProviderDocument{{ExternalID: "doc", Name: "Doc", Path: "doc", Revision: "r1"}}, Complete: true}, body: "body"}
	coordinator, err := documentsync.NewCoordinator(repository, provider, &fakeImporter{}, documentsync.CoordinatorOptions{WorkerID: "worker"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if _, err = coordinator.SyncRoot(ctx, root.ID); err != nil {
		t.Fatal(err)
	}
	documents, err := repository.ListDocuments(ctx, root.ID)
	if err != nil || len(documents) != 1 || documents[0].TargetScope != root.TargetScope() || documents[0].ProjectID != "" {
		t.Fatalf("documents=%#v %v", documents, err)
	}
	recent, err := repository.ListRecentRuns(ctx, root.ID, 1)
	if err != nil || len(recent) != 1 || recent[0].Status != documentsync.RunSucceeded || len(recent[0].Items) != 1 {
		t.Fatalf("recent=%#v %v", recent, err)
	}
	_, err = repository.MutateRoot(ctx, root.ID, func(value documentsync.SourceRoot) (documentsync.SourceRoot, error) {
		value.Task.KnowledgeBaseID = "other-kb"
		return value, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	documents, err = repository.ListDocuments(ctx, root.ID)
	if err != nil || len(documents) != 0 {
		t.Fatalf("cross-target documents=%#v %v", documents, err)
	}
	memberships, err := repository.ListRootMemberships(ctx, root.ID)
	if err != nil || len(memberships) != 0 {
		t.Fatalf("cross-target memberships=%#v %v", memberships, err)
	}
	var retained int
	if err = pool.QueryRow(ctx, `SELECT count(*) FROM document_sync_documents`).Scan(&retained); err != nil || retained != 1 {
		t.Fatalf("retained=%d %v", retained, err)
	}
}

func TestTaskPostgresMigrationPausesLegacyAndRetainsData(t *testing.T) {
	repository, pool := taskPostgres(t, 2)
	root := saveTestRoot(t, repository, "legacy", "folder")
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	migrated, err := repository.GetRoot(t.Context(), root.ID)
	if err != nil || !migrated.Paused || migrated.Task == nil || !migrated.Task.MigrationRequired || migrated.Task.LegacyProjectID != root.ProjectID || migrated.Task.KnowledgeBaseID != "" {
		t.Fatalf("migration=%#v %v", migrated, err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	again, _ := repository.GetRoot(t.Context(), root.ID)
	if again.Revision != migrated.Revision {
		t.Fatal("migration repeated")
	}
	var count int
	if err = pool.QueryRow(t.Context(), `SELECT count(*) FROM document_sync_roots`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("count=%d %v", count, err)
	}
}

func TestTaskPostgresConcurrentBarriersReserveQueryConnection(t *testing.T) {
	repository, _ := taskPostgres(t, 2)
	first := saveTaskRoot(t, repository, "first")
	second := saveTaskRoot(t, repository, "second")
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 2)
	go func() {
		done <- repository.WithRootWrite(ctx, first.ID, func(scoped context.Context) error {
			close(entered)
			<-release
			_, err := repository.GetRoot(scoped, first.ID)
			return err
		})
	}()
	<-entered
	go func() {
		done <- repository.WithRootWrite(ctx, second.ID, func(scoped context.Context) error { _, err := repository.GetRoot(scoped, second.ID); return err })
	}()
	close(release)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}
