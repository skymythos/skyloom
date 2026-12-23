package idempotency_test

import (
	"errors"
	"net/http"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	idempotency "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotency"
	idempotencytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotencytest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMemoryProjectPurgeFailureRetry(t *testing.T) {
	checkProjectPurgeFailureRetry(t, idempotencytest.NewMemoryStore())
}

func TestPostgresProjectPurgeFailureRetry(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store := idempotency.NewPostgresStore(pool)
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	checkProjectPurgeFailureRetry(t, store)
}

func checkProjectPurgeFailureRetry(t *testing.T, store idempotency.Store) {
	t.Helper()
	for _, status := range []int{400, 403, 404, 409, 500, 503} {
		identity := idempotency.Identity{ActorID: "owner", OperationID: "/api/v1/chat/projects/purge", Key: http.StatusText(status)}
		seedProjectPurgeReplay(t, store, identity, status)
		if _, err := store.Begin(t.Context(), identity, "different-payload"); !errors.Is(err, idempotency.ErrConflict) {
			t.Fatalf("status %d changed payload: %v", status, err)
		}
		if replay, err := store.Begin(t.Context(), identity, "digest"); err != nil || replay != nil {
			t.Fatalf("status %d retry: replay=%v err=%v", status, replay, err)
		}
		checkProjectPurgeReservation(t, store, identity)
		completeProjectPurgeReplay(t, store, identity, http.StatusOK)
		replay, err := store.Begin(t.Context(), identity, "digest")
		if err != nil || replay == nil || replay.Status != http.StatusOK || string(replay.Body) != "receipt" {
			t.Fatalf("status %d completed replay: replay=%v err=%v", status, replay, err)
		}
	}
	checkOtherReplayScopes(t, store)
	checkConcurrentProjectPurgeRetry(t, store)
}

func checkProjectPurgeReservation(t *testing.T, store idempotency.Store, identity idempotency.Identity) {
	t.Helper()
	if _, err := store.Begin(t.Context(), identity, "digest"); !errors.Is(err, idempotency.ErrInProgress) {
		t.Fatalf("retry reservation lost: %v", err)
	}
	if _, err := store.Begin(t.Context(), identity, "changed"); !errors.Is(err, idempotency.ErrConflict) {
		t.Fatalf("retry accepted changed payload: %v", err)
	}
	postgres, ok := store.(*idempotency.PostgresStore)
	if !ok {
		return
	}
	var state string
	var status *int
	var contentType *string
	var body []byte
	err := idempotency.PoolForTest(postgres).QueryRow(t.Context(), `SELECT state,response_status,response_content_type,response_body FROM http_idempotency_records WHERE actor_id=$1 AND operation_id=$2 AND idempotency_key=$3`, identity.ActorID, identity.OperationID, identity.Key).Scan(&state, &status, &contentType, &body)
	if err != nil || state != "in_progress" || status != nil || contentType != nil || body != nil {
		t.Fatalf("old failure retained: state=%s status=%v type=%v body=%q err=%v", state, status, contentType, body, err)
	}
}

func checkOtherReplayScopes(t *testing.T, store idempotency.Store) {
	t.Helper()
	identity := idempotency.Identity{ActorID: "owner", OperationID: "/api/v1/example/delete", Key: "same"}
	seedProjectPurgeReplay(t, store, identity, http.StatusConflict)
	replay, err := store.Begin(t.Context(), identity, "digest")
	if err != nil || replay == nil || replay.Status != http.StatusConflict {
		t.Fatalf("unrelated failure no longer replays: replay=%v err=%v", replay, err)
	}
	for _, other := range []idempotency.Identity{
		{ActorID: "other", OperationID: identity.OperationID, Key: identity.Key},
		{ActorID: identity.ActorID, OperationID: "/api/v1/chat/projects/purge", Key: identity.Key},
	} {
		if replay, err = store.Begin(t.Context(), other, "other-digest"); err != nil || replay != nil {
			t.Fatalf("separate identity blocked: identity=%v replay=%v err=%v", other, replay, err)
		}
	}
}

func checkConcurrentProjectPurgeRetry(t *testing.T, store idempotency.Store) {
	t.Helper()
	identity := idempotency.Identity{ActorID: "owner", OperationID: "/api/v1/chat/projects/purge", Key: "concurrent"}
	seedProjectPurgeReplay(t, store, identity, http.StatusConflict)
	const attempts = 8
	results := make(chan error, attempts)
	start := make(chan struct{})
	var workers sync.WaitGroup
	for range attempts {
		workers.Go(func() {
			<-start
			replay, err := store.Begin(t.Context(), identity, "digest")
			if replay != nil {
				err = errors.New("old failure replayed")
			}
			results <- err
		})
	}
	close(start)
	workers.Wait()
	close(results)
	accepted := 0
	for err := range results {
		if err == nil {
			accepted++
		} else if !errors.Is(err, idempotency.ErrInProgress) {
			t.Fatalf("concurrent retry: %v", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("concurrent retries accepted=%d want=1", accepted)
	}
}

func seedProjectPurgeReplay(t *testing.T, store idempotency.Store, identity idempotency.Identity, status int) {
	t.Helper()
	if replay, err := store.Begin(t.Context(), identity, "digest"); err != nil || replay != nil {
		t.Fatalf("seed begin: replay=%v err=%v", replay, err)
	}
	completeProjectPurgeReplay(t, store, identity, status)
}

func completeProjectPurgeReplay(t *testing.T, store idempotency.Store, identity idempotency.Identity, status int) {
	t.Helper()
	if err := store.Complete(t.Context(), identity, "digest", idempotency.Replay{Status: status, ContentType: "application/json", Body: []byte("receipt")}); err != nil {
		t.Fatal(err)
	}
}
