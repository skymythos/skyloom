package agentshttp

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// fakeLifecycle 记录暂停状态，删除时返回预设的错误。
type fakeLifecycle struct {
	paused    bool
	published *uint64
	deleteErr error
}

func (f *fakeLifecycle) ListFlows(context.Context, string) ([]agentsservice.FlowRecord, error) {
	return []agentsservice.FlowRecord{{Definition: automation.Definition{ID: "d"}, Paused: f.paused}}, nil
}
func (f *fakeLifecycle) GetFlow(_ context.Context, _, id string) (agentsservice.FlowRecord, error) {
	return agentsservice.FlowRecord{Definition: automation.Definition{ID: id, Revision: 1}, Paused: f.paused, PublishedRevision: f.published}, nil
}
func (f *fakeLifecycle) ListFlowOverviews(context.Context, string) ([]agentsservice.FlowOverview, error) {
	return []agentsservice.FlowOverview{{ID: "d", Name: "Flow", Paused: f.paused, DraftRevision: 1, PublishedRevision: f.published}}, nil
}
func (f *fakeLifecycle) SetPaused(_ context.Context, _, _ string, paused bool) error {
	f.paused = paused
	return nil
}
func (f *fakeLifecycle) DeleteFlow(context.Context, string, string) error { return f.deleteErr }

func serveLifecycle(h Handler, method, path, body, key string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	r = r.WithContext(iam.WithPrincipal(r.Context(), workspaceMember()))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestLifecycleRoutesPauseResumeAndDelete(t *testing.T) {
	store := &fakeLifecycle{}
	h := Handler{Service: &agentsservice.Service{Lifecycle: store, Store: triggerStore{}}}
	body := `{"workspaceId":"w","definitionId":"d"}`
	active := &agentsservice.FlowConflictError{Code: agentsservice.CodeFlowActive}
	for _, tc := range []struct {
		name, method, path, key string
		deleteErr               error
		status                  int
		contains                string
	}{
		{"pause needs a key", "POST", "/api/v1/cowork/definition-pause", "", nil, 400, "cowork.invalid"},
		{"pause", "POST", "/api/v1/cowork/definition-pause", "k1", nil, 200, `"paused":true`},
		{"list shows paused", "GET", "/api/v1/cowork/definition-list?workspaceId=w", "", nil, 200, `"paused":true`},
		{"resume", "POST", "/api/v1/cowork/definition-resume", "k2", nil, 200, `"paused":false`},
		{"get shows resumed", "GET", "/api/v1/cowork/definition-get?workspaceId=w&definitionId=d", "", nil, 200, `"paused":false`},
		{"delete active", "POST", "/api/v1/cowork/definition-delete", "k3", active, 409, `"code":"flow_active"`},
		{"delete not found", "POST", "/api/v1/cowork/definition-delete", "k4", agentsservice.ErrNotFound, 404, "cowork.not_found"},
		{"delete", "POST", "/api/v1/cowork/definition-delete", "k5", nil, 200, `"deleted":true`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store.deleteErr = tc.deleteErr
			w := serveLifecycle(h, tc.method, tc.path, body, tc.key)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.contains) {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
}

func TestLifecycleResumeRejectsMissingRevisionStore(t *testing.T) {
	store := &fakeLifecycle{paused: true}
	h := Handler{Service: &agentsservice.Service{Lifecycle: store}}
	w := serveLifecycle(h, "POST", "/api/v1/cowork/definition-resume", `{"workspaceId":"w","definitionId":"d"}`, "resume-unavailable")
	if w.Code != 503 || !store.paused {
		t.Fatalf("status = %d, paused = %v, body = %s", w.Code, store.paused, w.Body.String())
	}
}

func TestLifecycleRejectsUnknownFieldsAndSaveOfPaused(t *testing.T) {
	h := Handler{Service: &agentsservice.Service{Lifecycle: &fakeLifecycle{}}}
	if w := serveLifecycle(h, "POST", "/api/v1/cowork/definition-pause", `{"workspaceId":"w","definitionId":"d","paused":true}`, "k"); w.Code != 400 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := serveLifecycle(h, "POST", "/api/v1/cowork/definition-save", `{"workspaceId":"w","definition":{"workspaceId":"w","paused":true},"expectedRevision":0}`, ""); w.Code != 400 {
		t.Fatal("save accepted paused", w.Code, w.Body.String())
	}
}
