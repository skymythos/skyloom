package taskruntime

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/taskqueue"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type mergeRequestsReaderFixture struct {
	calls     int
	principal identity.Principal
	query     taskqueue.MergeRequestQuery
	err       error
}

func (f *mergeRequestsReaderFixture) ReadWorkMergeRequests(_ context.Context, p identity.Principal, q taskqueue.MergeRequestQuery) (taskqueue.MergeRequestReport, error) {
	f.calls++
	f.principal = p
	f.query = q
	return taskqueue.MergeRequestReport{Total: 41}, f.err
}

const mergeRequestsURL = "/api/v1/work/merge-requests?workspaceId=w&from=2026-10-01T00:00:00Z&to=2026-11-01T00:00:00Z"

func TestMergeRequestsUsesAuthenticatedScopeAndAllFilters(t *testing.T) {
	f := &mergeRequestsReaderFixture{}
	r := authenticatedRequest(http.MethodGet, mergeRequestsURL+"&projectId=p&page=2&size=10", nil)
	w := httptest.NewRecorder()
	New(Services{MergeRequests: f}).ServeHTTP(w, r)
	p, _ := identity.PrincipalFromContext(r.Context())
	if w.Code != 200 || f.calls != 1 || f.principal.SubjectID != p.SubjectID || f.query.ProjectID != "p" || f.query.Page != 2 {
		t.Fatalf("scope=%+v q=%+v response=%d %s", f.principal, f.query, w.Code, w.Body.String())
	}
}
func TestMergeRequestsRejectsForgedOwnerInvalidTimeAndMissingAccess(t *testing.T) {
	f := &mergeRequestsReaderFixture{}
	h := New(Services{MergeRequests: f})
	for _, url := range []string{mergeRequestsURL + "&ownerId=another", mergeRequestsURL + "&source=automation", mergeRequestsURL + "&page=0", "/api/v1/work/merge-requests?workspaceId=w&from=invalid&to=invalid", "/api/v1/work/merge-requests?workspaceId=another&from=2026-10-01T00:00:00Z&to=2026-11-01T00:00:00Z"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, authenticatedRequest(http.MethodGet, url, nil))
		if w.Code != 400 && w.Code != 403 {
			t.Fatalf("accepted %s: %d", url, w.Code)
		}
	}
	if f.calls != 0 {
		t.Fatal("invalid query reached store")
	}
}
func TestMergeRequestsFailsClosedWhenDependenciesFail(t *testing.T) {
	for _, tc := range []struct {
		services Services
		status   int
	}{{Services{}, 503}, {Services{MergeRequests: &mergeRequestsReaderFixture{err: collaborationrun.ErrForbidden}}, 403}, {Services{MergeRequests: &mergeRequestsReaderFixture{err: errors.New("storage")}}, 500}} {
		w := httptest.NewRecorder()
		New(tc.services).ServeHTTP(w, authenticatedRequest(http.MethodGet, mergeRequestsURL, nil))
		if w.Code != tc.status {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
}
