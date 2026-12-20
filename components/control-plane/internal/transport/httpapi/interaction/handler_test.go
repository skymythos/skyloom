package interactionhttp

import (
	"context"
	"encoding/json"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/interaction"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type testService struct {
	intent  domain.Intent
	scope   domain.Scope
	options domain.ListOptions
	calls   int
	state   domain.State
	err     error
}

func (s *testService) List(_ context.Context, scope domain.Scope, options domain.ListOptions) (domain.ItemPage, error) {
	s.scope, s.options = scope, options
	s.calls++
	return domain.ItemPage{Items: []domain.Item{}, Coverage: "partial"}, s.err
}
func (s *testService) GetItem(_ context.Context, scope domain.Scope, _ string) (domain.Item, error) {
	s.scope = scope
	s.calls++
	return domain.Item{}, s.err
}
func (s *testService) SubmitItem(_ context.Context, i domain.Intent) (domain.Receipt, error) {
	s.intent = i
	s.calls++
	return domain.Receipt{OperationID: "operation-a", State: s.state}, s.err
}
func (s *testService) Get(_ context.Context, scope domain.Scope, _ string) (domain.Receipt, error) {
	s.scope = scope
	s.calls++
	return domain.Receipt{OperationID: "operation-a", State: s.state}, s.err
}
func (s *testService) Lookup(_ context.Context, scope domain.Scope, _ string) (domain.Receipt, error) {
	s.scope = scope
	s.calls++
	return domain.Receipt{OperationID: "operation-a", State: s.state}, s.err
}
func request(method, path, body string, authenticated bool) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Idempotency-Key", "key-a")
	if authenticated {
		r = r.WithContext(iam.WithPrincipal(r.Context(), iam.Principal{SubjectID: "actor-a", WorkspaceIDs: []string{"ws-a"}}))
	}
	return r
}

const submitBody = `{"workspaceId":"ws-a","itemId":"item-a","expectedRequestVersion":"v1","actionId":"approve","inputs":{"reason":"reviewed"}}`

func TestSubmitUsesTrustedActorAndDurableReceipt(t *testing.T) {
	for _, state := range []domain.State{domain.Accepted, domain.Reconciling, domain.Confirmed, domain.Rejected} {
		service := &testService{state: state}
		handler := New(service, service)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, request(http.MethodPost, prefix+"action-submit", submitBody, true))
		expected := http.StatusAccepted
		if state == domain.Confirmed || state == domain.Rejected {
			expected = http.StatusOK
		}
		if w.Code != expected {
			t.Fatalf("%s: %d %s", state, w.Code, w.Body.String())
		}
		if service.intent.ActorUserID != "actor-a" || service.intent.IdempotencyKey != "key-a" || service.intent.RequestVersion != "v1" {
			t.Fatalf("bad scope %+v", service.intent)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("private receipt cached")
		}
	}
}
func TestInvalidAndUnauthorizedRequestsNeverReachDomain(t *testing.T) {
	for _, tc := range []struct {
		name, method, path, body, key string
		auth                          bool
		status                        int
	}{
		{"unauthenticated", http.MethodPost, prefix + "action-submit", submitBody, "key", false, 401},
		{"cross workspace", http.MethodPost, prefix + "action-submit", strings.Replace(submitBody, "ws-a", "ws-b", 1), "key", true, 403},
		{"spoof actor", http.MethodPost, prefix + "action-submit", strings.Replace(submitBody, `"workspaceId"`, `"actorUserId":"admin","workspaceId"`, 1), "key", true, 400},
		{"missing key", http.MethodPost, prefix + "action-submit", submitBody, "", true, 400},
		{"ambiguous key", http.MethodPost, prefix + "action-submit", submitBody, " key", true, 400},
		{"wrong method", http.MethodGet, prefix + "action-submit", "", "key", true, 405},
		{"unknown query", http.MethodGet, prefix + "item-list?workspaceId=ws-a&actorUserId=admin", "", "key", true, 400},
		{"duplicate workspace", http.MethodGet, prefix + "item-list?workspaceId=ws-a&workspaceId=ws-b", "", "key", true, 400},
		{"oversized page", http.MethodGet, prefix + "item-list?workspaceId=ws-a&limit=101", "", "key", true, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &testService{}
			h := New(s, s)
			r := request(tc.method, tc.path, tc.body, tc.auth)
			r.Header.Set("Idempotency-Key", tc.key)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status || s.calls != 0 {
				t.Fatalf("status=%d calls=%d body=%s", w.Code, s.calls, w.Body.String())
			}
		})
	}
}
func TestListPreservesIncompleteCountAndFilter(t *testing.T) {
	s := &testService{}
	w := httptest.NewRecorder()
	New(s, s).ServeHTTP(w, request(http.MethodGet, prefix+"item-list?workspaceId=ws-a&taskId=task-a&limit=7&cursor=next", "", true))
	if w.Code != 200 || s.options.TaskID != "task-a" || s.options.Limit != 7 || s.options.Cursor != "next" {
		t.Fatalf("%d %+v", w.Code, s.options)
	}
	var envelope struct{ Data map[string]any }
	if err := json.Unmarshal(w.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if v, ok := envelope.Data["count"]; !ok || v != nil {
		t.Fatalf("partial count invented %v", envelope.Data)
	}
}
func TestLookup404IsReadOnlyAndPrivate(t *testing.T) {
	s := &testService{err: domain.ErrNotFound}
	w := httptest.NewRecorder()
	New(s, s).ServeHTTP(w, request(http.MethodGet, prefix+"operation-lookup?workspaceId=ws-a", "", true))
	if w.Code != 404 || s.calls != 1 || s.scope.ActorUserID != "actor-a" || s.intent.ItemID != "" {
		t.Fatalf("status=%d service=%+v", w.Code, s)
	}
}
func TestDuplicateIdempotencyHeadersRejected(t *testing.T) {
	s := &testService{}
	r := request(http.MethodPost, prefix+"action-submit", submitBody, true)
	r.Header.Add("Idempotency-Key", "other")
	w := httptest.NewRecorder()
	New(s, s).ServeHTTP(w, r)
	if w.Code != 400 || s.calls != 0 {
		t.Fatal("ambiguous intent accepted")
	}
}
