package taskruntime

import (
	"context"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"net/http"
	"net/http/httptest"
	"testing"
)

type workbenchHTTPStub struct {
	*chatFilesStub
	q     workspaceagent.ProjectWorkbenchRequest
	actor string
	calls int
	err   error
}

func (s *workbenchHTTPStub) GetProjectWorkbench(_ context.Context, p iam.Principal, q workspaceagent.ProjectWorkbenchRequest) (api.ProjectWorkbenchSnapshot, error) {
	s.q = q
	s.actor = p.SubjectID
	s.calls++
	return api.ProjectWorkbenchSnapshot{SchemaVersion: 1}, s.err
}
func (s *workbenchHTTPStub) GetProjectWorkbenchEvents(ctx context.Context, p iam.Principal, q workspaceagent.ProjectWorkbenchRequest) (api.ProjectWorkbenchEvents, error) {
	_, err := s.GetProjectWorkbench(ctx, p, q)
	return api.ProjectWorkbenchEvents{SchemaVersion: 1, NextCursor: 8, Watermark: 9}, err
}
func (s *workbenchHTTPStub) GetProjectWorkbenchAnalytics(ctx context.Context, p iam.Principal, q workspaceagent.ProjectWorkbenchRequest) (api.ProjectAnalytics, error) {
	_, err := s.GetProjectWorkbench(ctx, p, q)
	return api.ProjectAnalytics{}, err
}
func TestProjectWorkbenchHTTPQueriesAndScope(t *testing.T) {
	s := &workbenchHTTPStub{chatFilesStub: &chatFilesStub{}}
	h := New(Services{Chat: s})
	base := "?workspaceId=w&projectId=p&parentConversationId=main"
	for _, suffix := range []string{"snapshot", "events", "analytics"} {
		path := "project-workbench-" + suffix + base
		if suffix == "events" {
			path += "&afterCursor=7&limit=2"
		}
		if suffix == "analytics" {
			path += "&from=2026-10-19T00:00:00Z&to=2026-10-20T00:00:00Z"
		}
		w := callThreadHTTP(h, http.MethodGet, path, "", "")
		if w.Code != 200 || s.actor != "user-1" || s.q.ProjectID != "p" || s.q.ParentConversationID != "main" {
			t.Fatalf("%s HTTP%d %s", suffix, w.Code, w.Body.String())
		}
		if suffix == "events" && (s.q.AfterCursor != 7 || s.q.Limit != 2) {
			t.Fatal("cursor not decoded")
		}
		if suffix == "analytics" && (s.q.From == nil || s.q.To == nil) {
			t.Fatal("window lost")
		}
	}
	for _, q := range []string{"&afterCursor=-1", "&afterCursor=bad", "&limit=0", "&limit=201", "&limit=bad", "&limit=1&limit=2", "&userId=foreign"} {
		n := s.calls
		w := callThreadHTTP(h, http.MethodGet, "project-workbench-events"+base+q, "", "")
		if w.Code != 400 || s.calls != n {
			t.Fatalf("invalid %s accepted: %d", q, w.Code)
		}
	}
	for _, q := range []string{"&from=invalid", "&from=2026-10-20T00:00:00Z&to=2026-10-19T00:00:00Z", "&to=invalid"} {
		w := callThreadHTTP(h, http.MethodGet, "project-workbench-analytics"+base+q, "", "")
		if w.Code != 400 {
			t.Fatalf("invalid window accepted %d", w.Code)
		}
	}
}
func TestProjectWorkbenchHTTPProjectionOptIn(t *testing.T) {
	s := &workbenchHTTPStub{chatFilesStub: &chatFilesStub{}}
	h := New(Services{Chat: s})
	for _, tt := range []struct {
		kind, view string
		status     int
		projected  bool
	}{
		{"events", "", 200, false},
		{"events", "projection-v1", 200, true},
		{"events", "unknown", 400, false},
		{"snapshot", "projection-v1", 200, false},
	} {
		r := authenticatedRequest(http.MethodGet, "/api/v1/chat/project-workbench-"+tt.kind+"?workspaceId=w&projectId=p&parentConversationId=main", nil)
		r.Header.Set("X-Fusion-Workbench-View", tt.view)
		w := httptest.NewRecorder()
		n := s.calls
		h.ServeHTTP(w, r)
		if w.Code != tt.status || (w.Code == 200 && s.q.ProjectionOnly != tt.projected) || (w.Code == 400 && s.calls != n) {
			t.Fatalf("%+v: HTTP %d request %+v", tt, w.Code, s.q)
		}
	}
}

func TestProjectWorkbenchHTTPFailures(t *testing.T) {
	for _, err := range []error{workspaceagent.ErrForbidden, workspaceagent.ErrNotFound, workspaceagent.ErrAgentServerUnavailable} {
		s := &workbenchHTTPStub{chatFilesStub: &chatFilesStub{}, err: err}
		h := New(Services{Chat: s})
		for _, suffix := range []string{"snapshot", "events", "analytics"} {
			w := callThreadHTTP(h, http.MethodGet, "project-workbench-"+suffix+"?workspaceId=w&projectId=p&parentConversationId=main", "", "")
			if w.Code < 400 {
				t.Fatalf("failure became HTTP%d", w.Code)
			}
		}
	}
	for _, h := range []*Handler{New(Services{}), New(Services{Chat: &chatFilesStub{}})} {
		w := callThreadHTTP(h, http.MethodGet, "project-workbench-snapshot?workspaceId=w&projectId=p&parentConversationId=main", "", "")
		if w.Code != 503 {
			t.Fatalf("missing service HTTP%d", w.Code)
		}
	}
	s := &workbenchHTTPStub{chatFilesStub: &chatFilesStub{}}
	h := New(Services{Chat: s})
	for _, path := range []string{"project-workbench-snapshot?workspaceId=other&projectId=p&parentConversationId=main", "project-workbench-snapshot?workspaceId=w&projectId=p"} {
		w := callThreadHTTP(h, http.MethodGet, path, "", "")
		if w.Code < 400 {
			t.Fatal("scope accepted")
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/api/v1/chat/project-workbench-snapshot?workspaceId=w&projectId=p&parentConversationId=main", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 401 || s.calls != 0 {
		t.Fatal("anonymous request reached workbench")
	}
}
