package records

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"github.com/jackc/pgx/v5/pgxpool"
)

func testStore(t *testing.T) (*Store, *pgxpool.Pool) {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store, err := New(t.Context(), pool)
	if err != nil {
		t.Fatal(err)
	}
	return store, pool
}
func TestRecordsNamespaceCASAndImmutableCommandReceipt(t *testing.T) {
	store, _ := testStore(t)
	scope := projectmemory.Scope{UserID: "alice", WorkspaceID: "workspace", ProjectID: "inputs", AgentID: "root", AudienceID: "personal", Kind: "execution"}
	command := projectmemory.Command{Operation: "project.memory.upsert", Scope: scope, IdempotencyKey: "one", Memory: api.ProjectMemory{ID: "input", Content: `{"text":"actual input"}`}}
	first, err := store.ApplyProjectMemory(t.Context(), command)
	if err != nil || first.Revision != 1 {
		t.Fatalf("create: %+v %v", first, err)
	}
	edit := command
	edit.IdempotencyKey = "two"
	edit.ExpectedRevision = first.Revision
	edit.Memory.Content = `{"text":"new input"}`
	second, err := store.ApplyProjectMemory(t.Context(), edit)
	if err != nil || second.Revision != 2 {
		t.Fatalf("edit: %+v %v", second, err)
	}
	replay, err := store.ApplyProjectMemory(t.Context(), command)
	if err != nil || replay.Content != first.Content || replay.Revision != 1 {
		t.Fatalf("receipt changed: %+v %v", replay, err)
	}
	command.Memory.Content = "changed"
	if _, err = store.ApplyProjectMemory(t.Context(), command); !errors.Is(err, projectmemory.ErrConflict) {
		t.Fatalf("same key changed: %v", err)
	}
	scopes := []projectmemory.Scope{scope, scope, scope, scope, scope, scope}
	scopes[0].UserID = "bob"
	scopes[1].WorkspaceID = "other"
	scopes[2].ProjectID = "other"
	scopes[3].AgentID = "other"
	scopes[4].AudienceID = "group"
	scopes[5].Kind = "other"
	for _, other := range scopes {
		if _, err = store.Get(t.Context(), other, "input"); !errors.Is(err, projectmemory.ErrNotFound) {
			t.Fatalf("namespace escaped: %v", err)
		}
	}
	reopened, err := New(t.Context(), store.pool.(*pgxpool.Pool))
	if err != nil {
		t.Fatal(err)
	}
	current, err := reopened.Get(t.Context(), scope, "input")
	if err != nil || current.Content != second.Content {
		t.Fatalf("restart: %+v %v", current, err)
	}
}
func TestRecordsConcurrentCASAndTransactionRollback(t *testing.T) {
	store, _ := testStore(t)
	scope := projectmemory.Scope{UserID: "alice", ProjectID: "inputs"}
	var wg sync.WaitGroup
	results := make(chan error, 8)
	for i := range 8 {
		wg.Go(func() {
			_, err := store.ApplyProjectMemory(t.Context(), projectmemory.Command{Operation: "project.memory.upsert", Scope: scope, IdempotencyKey: fmt.Sprint(i), Memory: api.ProjectMemory{ID: "same", Content: "input"}})
			results <- err
		})
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		} else if !errors.Is(err, projectmemory.ErrConflict) {
			t.Fatal(err)
		}
	}
	if success != 1 {
		t.Fatalf("concurrent writers=%d", success)
	}
	failure := errors.New("abort")
	err := store.WithLock(t.Context(), "delivery", func(tx *Store) error {
		_, err := tx.ApplyProjectMemory(t.Context(), projectmemory.Command{Operation: "project.memory.upsert", Scope: scope, IdempotencyKey: "rollback", Memory: api.ProjectMemory{ID: "rollback", Content: "input"}})
		if err != nil {
			return err
		}
		return failure
	})
	if !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if _, err = store.Get(t.Context(), scope, "rollback"); !errors.Is(err, projectmemory.ErrNotFound) {
		t.Fatalf("rollback persisted: %v", err)
	}
}
func TestEpochIsDurableWithoutReadingLegacyMemory(t *testing.T) {
	store, pool := testStore(t)
	if _, err := pool.Exec(t.Context(), `CREATE TABLE legacy_memory(secret text);INSERT INTO legacy_memory VALUES('leave untouched')`); err != nil {
		t.Fatal(err)
	}
	epoch, err := store.MemoryEpoch(t.Context())
	if err != nil || epoch.Before(time.Now().Add(-time.Minute)) {
		t.Fatalf("epoch: %v %v", epoch, err)
	}
	reopened, err := New(t.Context(), pool)
	if err != nil {
		t.Fatal(err)
	}
	same, err := reopened.MemoryEpoch(t.Context())
	if err != nil || !same.Equal(epoch) {
		t.Fatalf("epoch changed: %v %v", same, err)
	}
	var value string
	if err = pool.QueryRow(t.Context(), `SELECT secret FROM legacy_memory`).Scan(&value); err != nil || value != "leave untouched" {
		t.Fatalf("legacy changed: %s %v", value, err)
	}
	rows, err := store.ListProjectMemories(t.Context(), projectmemory.Scope{UserID: "alice", ProjectID: "inputs"}, true)
	if err != nil || len(rows) != 0 {
		t.Fatalf("backfill occurred: %+v %v", rows, err)
	}
}

func TestRecordsPaginationReturnsOnlyTheRequestedPageAndFullTotal(t *testing.T) {
	store, _ := testStore(t)
	scope := projectmemory.Scope{UserID: "alice", WorkspaceID: "memory", ProjectID: "recalls"}
	for i := range 130 {
		id := fmt.Sprintf("event-%03d", i)
		if _, err := store.ApplyProjectMemory(t.Context(), projectmemory.Command{Operation: "project.memory.upsert", Scope: scope, IdempotencyKey: id, Memory: api.ProjectMemory{ID: id, Content: id}}); err != nil {
			t.Fatal(err)
		}
	}
	first, total, err := store.ListRecordsPage(t.Context(), scope, 0, 20)
	if err != nil || len(first) != 20 || total != 130 {
		t.Fatalf("first page: %d %d %v", len(first), total, err)
	}
	last, total, err := store.ListRecordsPage(t.Context(), scope, 120, 20)
	if err != nil || len(last) != 10 || total != 130 || first[0].ID == last[0].ID {
		t.Fatalf("last page: %d %d %v", len(last), total, err)
	}
	empty, total, err := store.ListRecordsPage(t.Context(), scope, 1000, 20)
	if err != nil || len(empty) != 0 || total != 130 {
		t.Fatalf("empty page: %d %d %v", len(empty), total, err)
	}
	scope.UserID = "bob"
	other, total, err := store.ListRecordsPage(t.Context(), scope, 0, 20)
	if err != nil || len(other) != 0 || total != 0 {
		t.Fatalf("foreign page: %d %d %v", len(other), total, err)
	}
}

func TestBindMemoryEmbeddingFreezesModelAndDimension(t *testing.T) {
	store, pool := testStore(t)
	if err := store.BindMemoryEmbedding(t.Context(), "", 1024); !errors.Is(err, projectmemory.ErrInvalid) {
		t.Fatalf("empty model=%v", err)
	}
	if err := store.BindMemoryEmbedding(t.Context(), "BAAI/bge-m3", 0); !errors.Is(err, projectmemory.ErrInvalid) {
		t.Fatalf("zero dimension=%v", err)
	}
	if err := store.BindMemoryEmbedding(t.Context(), "BAAI/bge-m3", 1024); err != nil {
		t.Fatalf("first bind: %v", err)
	}
	reopened, err := New(t.Context(), pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = reopened.BindMemoryEmbedding(t.Context(), "BAAI/bge-m3", 1024); err != nil {
		t.Fatalf("same model rebind: %v", err)
	}
	if err = reopened.BindMemoryEmbedding(t.Context(), "text-embedding-3-small", 1024); !errors.Is(err, projectmemory.ErrConflict) {
		t.Fatalf("model drift=%v", err)
	}
	if err = reopened.BindMemoryEmbedding(t.Context(), "BAAI/bge-m3", 1536); !errors.Is(err, projectmemory.ErrConflict) {
		t.Fatalf("dimension drift=%v", err)
	}
}
