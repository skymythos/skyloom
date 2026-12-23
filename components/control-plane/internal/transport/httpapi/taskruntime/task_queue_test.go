package taskruntime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/taskqueue"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type queueReaderFixture struct {
	principal identity.Principal
	query     taskqueue.Query
	calls     int
	err       error
}

func (f *queueReaderFixture) ListTaskQueue(_ context.Context, p identity.Principal, q taskqueue.Query) (taskqueue.Page, error) {
	f.principal, f.query = p, q
	f.calls++
	return taskqueue.Page{Total: 41, Items: []taskqueue.Item{{Source: "work", ID: "work", Title: "代码开发", Status: "running"}}}, f.err
}

func TestTaskQueueUsesAuthenticatedPrincipalAndOnePagination(t *testing.T) {
	reader := &queueReaderFixture{}
	request := authenticatedRequest(http.MethodGet, "/api/v1/task/queue-list?workspaceId=w&page=3&size=10&query=needle&status=running", nil)
	response := httptest.NewRecorder()
	New(Services{Queue: reader}).ServeHTTP(response, request)
	p, _ := identity.PrincipalFromContext(request.Context())
	if response.Code != http.StatusOK || reader.principal.SubjectID != p.SubjectID || reader.query != (taskqueue.Query{WorkspaceID: "w", Page: 3, Size: 10, Query: "needle", Status: "running"}) {
		t.Fatalf("query=%+v principal=%+v response=%d %s", reader.query, reader.principal, response.Code, response.Body.String())
	}
	var envelope struct {
		Total int
		Data  []taskqueue.Item
	}
	if json.Unmarshal(response.Body.Bytes(), &envelope) != nil || envelope.Total != 41 || len(envelope.Data) != 1 || envelope.Data[0].Title != "代码开发" {
		t.Fatalf("lost queue projection: %s", response.Body.String())
	}
}

func TestTaskQueueRejectsInvalidOrForgedScopeBeforeReading(t *testing.T) {
	reader := &queueReaderFixture{}
	handler := New(Services{Queue: reader})
	for _, query := range []string{"", "workspaceId=w&ownerId=other", "workspaceId=w&kind=research", "workspaceId=w&status=active", "workspaceId=w&status=unknown", "workspaceId=w&page=0", "workspaceId=w&size=101", "workspaceId=w&page=9223372036854775807&size=100", "workspaceId=another"} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, authenticatedRequest(http.MethodGet, "/api/v1/task/queue-list?"+query, nil))
		if response.Code != 400 && response.Code != 403 {
			t.Fatalf("accepted query %q: %d %s", query, response.Code, response.Body.String())
		}
	}
	if reader.calls != 0 {
		t.Fatal("invalid query reached store")
	}
}

func TestTaskQueueFailureIsNotPartialSuccess(t *testing.T) {
	for _, tc := range []struct {
		name     string
		services Services
		want     int
	}{
		{"unavailable", Services{}, 503},
		{"revoked", Services{Queue: &queueReaderFixture{err: collaborationrun.ErrForbidden}}, 403},
		{"dependency", Services{Queue: &queueReaderFixture{err: errors.New("database unavailable")}}, 500},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			New(tc.services).ServeHTTP(response, authenticatedRequest(http.MethodGet, "/api/v1/task/queue-list?workspaceId=w", nil))
			if response.Code != tc.want {
				t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
			}
			var envelope map[string]any
			if json.Unmarshal(response.Body.Bytes(), &envelope) != nil || envelope["total"] != nil {
				t.Fatalf("failure exposed partial page: %s", response.Body.String())
			}
		})
	}
}

type inboxQueueReader struct{ queueReaderFixture }

func (f *inboxQueueReader) ListTaskQueue(_ context.Context, _ identity.Principal, q taskqueue.Query) (taskqueue.Page, error) {
	return taskqueue.Page{Items: []taskqueue.Item{}, SnapshotVersion: "revision", NotModified: q.KnownRevision == "revision"}, f.err
}

func TestTaskQueueConditionalReadStillChecksAccess(t *testing.T) {
	reader := &inboxQueueReader{}
	handler := New(Services{Queue: reader})
	check := func(page, tag string, expected int) {
		t.Helper()
		r := authenticatedRequest(http.MethodGet, "/api/v1/task/queue-list?workspaceId=w&status=paused&size=20&page="+page, nil)
		r.Header.Set("X-Fusion-Inbox-View", "summary-v1")
		r.Header.Set("If-None-Match", tag)
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, r)
		if out.Code != expected || (expected == 304 && (out.Body.Len() != 0 || out.Header().Get("ETag") != tag)) || (expected == 403 && out.Header().Get("X-Fusion-Inbox-Revision") != "") {
			t.Fatalf("response: %d %+v %s", out.Code, out.Header(), out.Body.String())
		}
	}
	check("1", `W/"revision-100"`, 200)
	check("2", `W/"revision-20"`, 200)
	check("1", `W/"revision-20"`, 304)
	reader.err = collaborationrun.ErrForbidden
	check("1", `W/"revision-20"`, 403)
}

func (f *queueReaderFixture) ListTaskFollowups(_ context.Context, p identity.Principal, q taskqueue.FollowupQuery) ([]taskqueue.FollowupStatus, error) {
	f.principal = p
	f.calls++
	return []taskqueue.FollowupStatus{{TaskID: q.Items[0].TaskID, QuestionID: q.Items[0].QuestionID, State: "known", Status: "paused", QuestionState: "pending"}}, f.err
}

func TestTaskFollowupsUseAuthenticatedScope(t *testing.T) {
	t.Parallel()
	service := &queueReaderFixture{}
	handler := New(Services{Queue: service})
	read := func(payload string) *httptest.ResponseRecorder {
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, authenticatedRequest(http.MethodPost, "/api/v1/task/followup-list", []byte(payload)))
		return out
	}
	for _, body := range []string{
		`{"workspaceId":"w","items":[]}`,
		`{"workspaceId":"other","items":[{"taskId":"t"}]}`,
		`{"workspaceId":"w","userId":"other","items":[{"taskId":"t"}]}`,
		`{"workspaceId":"w","items":[{"taskId":"t","userId":"other"}]}`,
	} {
		if out := read(body); (out.Code != 400 && out.Code != 403) || service.calls != 0 {
			t.Fatalf("invalid scope=%s response=%d calls=%d", body, out.Code, service.calls)
		}
	}
	const input = `{"workspaceId":"w","items":[{"taskId":"t","questionId":"q"}]}`
	out := read(input)
	var response struct {
		Data struct {
			UserID, WorkspaceID string
			Items               []taskqueue.FollowupStatus
		}
	}
	if err := json.Unmarshal(out.Body.Bytes(), &response); err != nil || out.Code != 200 || out.Header().Get("Cache-Control") != "no-store" || response.Data.WorkspaceID != "w" || response.Data.UserID != "user-1" || service.principal.SubjectID != "user-1" || len(response.Data.Items) != 1 || response.Data.Items[0].QuestionID != "q" {
		t.Fatalf("invalid reply: %d %s err=%v", out.Code, out.Body.String(), err)
	}
	service.err = collaborationrun.ErrForbidden
	if out = read(input); out.Code != 403 {
		t.Fatalf("revoked %d", out.Code)
	}
	service.err = errors.New("db")
	if out = read(input); out.Code != 500 {
		t.Fatalf("db %d", out.Code)
	}
}
