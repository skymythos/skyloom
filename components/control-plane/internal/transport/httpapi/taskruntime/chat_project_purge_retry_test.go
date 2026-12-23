package taskruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotency"
	idempotencytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotencytest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5/pgxpool"
)

type purgeRetryService struct{ *projectHTTPStub }

func (s *purgeRetryService) ProjectOperation(ctx context.Context, principal iam.Principal, request api.Request) (json.RawMessage, error) {
	if _, err := s.projectHTTPStub.ProjectOperation(ctx, principal, request); err != nil {
		return nil, err
	}
	return json.Marshal(api.ProjectPurgeResult{ProjectID: request.ProjectID, Purged: true})
}

func TestChatProjectPurgeHTTPRetriesFailedReceipt(t *testing.T) {
	checkPurgeHTTPFailureRetry(t, idempotencytest.NewMemoryStore())
}

func TestChatProjectPurgeHTTPRetriesPostgresFailureReceipt(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	store := idempotency.NewPostgresStore(pool)
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	checkPurgeHTTPFailureRetry(t, store)
	t.Run("canceled-request-completion", func(t *testing.T) { checkPurgeHTTPCanceledCompletion(t, store) })
}

func checkPurgeHTTPCanceledCompletion(t *testing.T, store idempotency.Store) {
	t.Helper()
	const body = `{"workspaceId":"w","projectId":"p","confirmName":"Archived","expectedRevision":7}`
	stub := &purgeRetryService{&projectHTTPStub{chatFilesStub: &chatFilesStub{}, err: workspaceagent.ErrConflict}}
	request := authenticatedRequest(http.MethodPost, "/api/v1/chat/projects/purge", []byte(body))
	request.Header.Set("Idempotency-Key", "canceled-purge")
	ctx, cancel := context.WithCancel(request.Context())
	defer cancel()
	request = request.WithContext(ctx)
	route := New(Services{Chat: stub})
	handler := idempotency.Middleware(store, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancel()
		route.ServeHTTP(w, r)
	}))
	first := httptest.NewRecorder()
	handler.ServeHTTP(first, request)
	if ctx.Err() == nil || first.Code != http.StatusConflict || strings.Contains(first.Body.String(), "idempotency_unavailable") {
		t.Fatalf("canceled handler did not persist refusal: code=%d body=%s err=%v", first.Code, first.Body, ctx.Err())
	}
	stub.err = nil
	retry := requestPurgeHTTP(handler, "canceled-purge", body)
	if retry.Code != http.StatusOK || len(stub.requests) != 2 || retry.Header().Get("Idempotency-Replayed") != "" {
		t.Fatalf("canceled request left permanent in_progress: code=%d body=%s calls=%d", retry.Code, retry.Body, len(stub.requests))
	}
}

func checkPurgeHTTPFailureRetry(t *testing.T, store idempotency.Store) {
	t.Helper()
	const body = `{"workspaceId":"w","projectId":"p","confirmName":"Archived","expectedRevision":7}`
	for _, legacy := range []bool{false, true} {
		name := "first-failure"
		if legacy {
			name = "legacy-cached-failure"
		}
		t.Run(name, func(t *testing.T) {
			stub := &purgeRetryService{&projectHTTPStub{chatFilesStub: &chatFilesStub{}, err: workspaceagent.ErrConflict}}
			handler := idempotency.Middleware(store, New(Services{Chat: stub}))
			if legacy {
				seedLegacyPurgeHTTPFailure(t, store, name, body)
			} else if result := requestPurgeHTTP(handler, name, body); result.Code != http.StatusConflict {
				t.Fatalf("first refusal=%d %s", result.Code, result.Body)
			}
			beforeRetry := len(stub.requests)
			stub.err = nil
			result := requestPurgeHTTP(handler, name, body)
			if result.Code != http.StatusOK || result.Header().Get("Idempotency-Replayed") != "" || len(stub.requests) != beforeRetry+1 {
				t.Fatalf("retry did not enter handler: code=%d body=%s calls=%d", result.Code, result.Body, len(stub.requests))
			}
			checkPurgeHTTPSuccessReplay(t, handler, stub, name, body, result)
		})
	}
	checkPurgeHTTPInvalidRetry(t, store)
}

func checkPurgeHTTPSuccessReplay(t *testing.T, handler http.Handler, stub *purgeRetryService, key, body string, success *httptest.ResponseRecorder) {
	t.Helper()
	calls := len(stub.requests)
	stub.err = workspaceagent.ErrConflict
	replay := requestPurgeHTTP(handler, key, body)
	if replay.Code != http.StatusOK || replay.Header().Get("Idempotency-Replayed") != "true" || replay.Body.String() != success.Body.String() || len(stub.requests) != calls {
		t.Fatalf("success did not replay: code=%d body=%s calls=%d", replay.Code, replay.Body, len(stub.requests))
	}
	for _, changed := range []string{
		strings.Replace(body, "Archived", "wrong", 1),
		strings.Replace(body, `"p"`, `"other-project"`, 1),
	} {
		conflict := requestPurgeHTTP(handler, key, changed)
		if conflict.Code != http.StatusConflict || !strings.Contains(conflict.Body.String(), "request.idempotency_conflict") || len(stub.requests) != calls {
			t.Fatalf("changed delete scope accepted: code=%d body=%s", conflict.Code, conflict.Body)
		}
	}
	stub.err = nil
	other := requestPurgeHTTP(handler, key+"-other-project", strings.Replace(body, `"p"`, `"other-project"`, 1))
	if other.Code != http.StatusOK || len(stub.requests) != calls+1 || stub.requests[calls].ProjectID != "other-project" {
		t.Fatalf("separate project blocked: code=%d body=%s calls=%d", other.Code, other.Body, len(stub.requests))
	}
}

func checkPurgeHTTPInvalidRetry(t *testing.T, store idempotency.Store) {
	t.Helper()
	stub := &purgeRetryService{&projectHTTPStub{chatFilesStub: &chatFilesStub{}}}
	handler := New(Services{Chat: stub})
	calls := 0
	wrapped := idempotency.Middleware(store, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		handler.ServeHTTP(w, r)
	}))
	for range 2 {
		result := requestPurgeHTTP(wrapped, "invalid", `{"workspaceId":"w","projectId":"p","expectedRevision":0}`)
		if result.Code != http.StatusBadRequest || result.Header().Get("Idempotency-Replayed") != "" {
			t.Fatalf("invalid retry=%d %s", result.Code, result.Body)
		}
	}
	if calls != 2 || len(stub.requests) != 0 {
		t.Fatalf("invalid input reached domain or skipped validation: calls=%d domain=%d", calls, len(stub.requests))
	}
}

func seedLegacyPurgeHTTPFailure(t *testing.T, store idempotency.Store, key, body string) {
	t.Helper()
	path := "/api/v1/chat/projects/purge"
	identity := idempotency.Identity{ActorID: "user-1", OperationID: path, Key: key}
	sum := sha256.Sum256([]byte(http.MethodPost + "\x00" + path + "\x00\x00" + body))
	digest := hex.EncodeToString(sum[:])
	if replay, err := store.Begin(t.Context(), identity, digest); err != nil || replay != nil {
		t.Fatalf("seed begin: replay=%v err=%v", replay, err)
	}
	legacy := idempotency.Replay{Status: http.StatusConflict, ContentType: "application/json", Body: []byte(`{"code":"chat.conflict","data":{"traceId":"old-failure"}}`)}
	if err := store.Complete(t.Context(), identity, digest, legacy); err != nil {
		t.Fatal(err)
	}
}

func requestPurgeHTTP(handler http.Handler, key, body string) *httptest.ResponseRecorder {
	request := authenticatedRequest(http.MethodPost, "/api/v1/chat/projects/purge", []byte(body))
	request.Header.Set("Idempotency-Key", key)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}
