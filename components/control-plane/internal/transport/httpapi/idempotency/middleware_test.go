package idempotency_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	idempotency "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotency"
	idempotencytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotencytest"
)

func TestMiddlewareReplaysAndRejectsConflictingPayload(t *testing.T) {
	invocations := 0
	handler := idempotency.Middleware(idempotencytest.NewMemoryStore(), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		invocations++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"code":"ok","info":"","data":{"id":"one"}}`))
	}))
	request := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/example/create", strings.NewReader(body))
		r.Header.Set("Idempotency-Key", "same")
		principal := iam.Principal{SubjectID: "user-one"}
		r = r.WithContext(iam.WithPrincipal(context.Background(), principal))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	first := request(`{"name":"one"}`)
	second := request(`{"name":"one"}`)
	conflict := request(`{"name":"two"}`)
	if first.Code != http.StatusCreated || second.Code != http.StatusCreated || second.Header().Get("Idempotency-Replayed") != "true" || invocations != 1 {
		t.Fatalf("first=%d second=%d replay=%q invocations=%d", first.Code, second.Code, second.Header().Get("Idempotency-Replayed"), invocations)
	}
	if conflict.Code != http.StatusConflict || !strings.Contains(conflict.Body.String(), "request.idempotency_conflict") {
		t.Fatalf("conflict = %d %s", conflict.Code, conflict.Body.String())
	}
}

func TestMemoryStoreReportsInProgress(t *testing.T) {
	store := idempotencytest.NewMemoryStore()
	identity := idempotency.Identity{ActorID: "user", OperationID: "operation", Key: "key"}
	if replay, err := store.Begin(t.Context(), identity, "digest"); err != nil || replay != nil {
		t.Fatalf("first begin = %#v, %v", replay, err)
	}
	if _, err := store.Begin(t.Context(), identity, "digest"); !errors.Is(err, idempotency.ErrInProgress) {
		t.Fatalf("second begin error = %v", err)
	}
}

func TestMiddlewareNeverPersistsInitialPasswordResponse(t *testing.T) {
	store := idempotencytest.NewMemoryStore()
	invocations := 0
	handler := idempotency.Middleware(store, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		invocations++
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write([]byte(`{"initialPassword":"secret-value"}`))
	}))
	request := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/workspace-access/member-create", strings.NewReader(`{"email":"member@example.com"}`))
		r.Header.Set("Idempotency-Key", "same")
		r = r.WithContext(iam.WithPrincipal(r.Context(), iam.Principal{SubjectID: "admin"}))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	first, second := request(), request()
	if invocations != 2 || first.Header().Get("Idempotency-Replayed") != "" || second.Header().Get("Idempotency-Replayed") != "" {
		t.Fatalf("password response entered replay path: invocations=%d first=%q second=%q", invocations, first.Header().Get("Idempotency-Replayed"), second.Header().Get("Idempotency-Replayed"))
	}
	if store.EntryCount() != 0 {
		t.Fatalf("password response persisted in idempotency store: %d", store.EntryCount())
	}
}

func TestIdempotencyCannotReplayAcrossExecutionEnvironments(t *testing.T) {
	calls := 0
	handler := idempotency.Middleware(idempotencytest.NewMemoryStore(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(200) }))
	request := func(machine string) int {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/chat/send", strings.NewReader(`{"text":"hello"}`))
		r.Header.Set("Idempotency-Key", "same")
		r.Header.Set("X-Fusion-Machine-ID", machine)
		r = r.WithContext(iam.WithPrincipal(r.Context(), iam.Principal{SubjectID: "owner"}))
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, r)
		return out.Code
	}
	if request("machine-a") != 200 || request("machine-a") != 200 || request("machine-b") != 409 || request("") != 409 || calls != 1 {
		t.Fatalf("cross-environment replay or execution: calls=%d", calls)
	}
}
