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

type overviewReaderFixture struct {
	calls     int
	principal identity.Principal
	query     taskqueue.OverviewQuery
	err       error
}

func (f *overviewReaderFixture) ReadWorkOverview(_ context.Context, p identity.Principal, q taskqueue.OverviewQuery) (taskqueue.Overview, error) {
	f.calls++
	f.principal = p
	f.query = q
	return taskqueue.Overview{Total: 41}, f.err
}

const overviewURL = "/api/v1/work/overview?workspaceId=w&from=2026-10-01T00:00:00Z&to=2026-11-01T00:00:00Z"

func TestOverviewUsesAuthenticatedScopeAndAllFilters(t *testing.T) {
	f := &overviewReaderFixture{}
	r := authenticatedRequest(http.MethodGet, overviewURL+"&projectId=p&page=2&size=10", nil)
	w := httptest.NewRecorder()
	New(Services{Overview: f}).ServeHTTP(w, r)
	p, _ := identity.PrincipalFromContext(r.Context())
	if w.Code != 200 || f.calls != 1 || f.principal.SubjectID != p.SubjectID || f.query.ProjectID != "p" || f.query.Page != 2 {
		t.Fatalf("scope=%+v q=%+v response=%d %s", f.principal, f.query, w.Code, w.Body.String())
	}
}
func TestOverviewRejectsForgedOwnerInvalidTimeAndMissingAccess(t *testing.T) {
	f := &overviewReaderFixture{}
	h := New(Services{Overview: f})
	for _, url := range []string{overviewURL + "&ownerId=another", overviewURL + "&source=work", overviewURL + "&agentId=a", overviewURL + "&page=0", "/api/v1/work/overview?workspaceId=w&from=invalid&to=invalid", "/api/v1/work/overview?workspaceId=another&from=2026-10-01T00:00:00Z&to=2026-11-01T00:00:00Z"} {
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
func TestOverviewFailsClosedWhenDependenciesFail(t *testing.T) {
	for _, tc := range []struct {
		services Services
		status   int
	}{{Services{}, 503}, {Services{Overview: &overviewReaderFixture{err: collaborationrun.ErrForbidden}}, 403}, {Services{Overview: &overviewReaderFixture{err: errors.New("storage")}}, 500}} {
		w := httptest.NewRecorder()
		New(tc.services).ServeHTTP(w, authenticatedRequest(http.MethodGet, overviewURL, nil))
		if w.Code != tc.status {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
}
