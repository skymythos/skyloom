package taskruntime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type workReaderFixture struct {
	principal identity.Principal
	query     nativereport.ListQuery
	err       error
}

func (f *workReaderFixture) ListWorks(_ context.Context, p identity.Principal, q nativereport.ListQuery) (nativereport.Page, error) {
	f.principal, f.query = p, q
	return nativereport.Page{Works: []nativereport.Work{{ID: "root", ConversationID: "original-conversation", State: "active"}}, Total: 37}, f.err
}

func TestWorkListUsesAuthenticatedOwnerAndIndependentPagination(t *testing.T) {
	reader := &workReaderFixture{}
	h := New(Services{Works: reader})
	r := authenticatedRequest(http.MethodGet, "/api/v1/work/list?workspaceId=w&page=2&size=10&state=active&query=report", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("status=%d %s", w.Code, w.Body.String())
	}
	p, _ := identity.PrincipalFromContext(r.Context())
	if reader.principal.SubjectID != p.SubjectID || reader.query.Page != 2 || reader.query.Size != 10 || reader.query.State != "active" || reader.query.Query != "report" {
		t.Fatalf("query escaped owner scope: %+v", reader)
	}
	var envelope struct {
		Total int                 `json:"total"`
		Data  []nativereport.Work `json:"data"`
	}
	if json.Unmarshal(w.Body.Bytes(), &envelope) != nil || envelope.Total != 37 || envelope.Data[0].ID != "root" {
		t.Fatalf("wrong envelope: %s", w.Body.String())
	}
}

func TestWorkListRejectsInvalidScopeAndMapsAuthorityFailure(t *testing.T) {
	for _, query := range []string{"workspaceId=w&page=0", "workspaceId=w&size=101", "workspaceId=w&state=madeup", "workspaceId=w&ownerId=another"} {
		h := New(Services{Works: &workReaderFixture{}})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, authenticatedRequest(http.MethodGet, "/api/v1/work/list?"+query, nil))
		if w.Code != 400 {
			t.Fatalf("bad query accepted: %s status=%d", query, w.Code)
		}
	}
	for _, tc := range []struct {
		services Services
		want     int
	}{{Services{}, 503}, {Services{Works: &workReaderFixture{err: collaborationrun.ErrForbidden}}, 403}, {Services{Works: &workReaderFixture{err: nativereport.ErrInvalid}}, 500}} {
		w := httptest.NewRecorder()
		New(tc.services).ServeHTTP(w, authenticatedRequest(http.MethodGet, "/api/v1/work/list?workspaceId=w", nil))
		if w.Code != tc.want {
			t.Fatalf("status=%d want=%d", w.Code, tc.want)
		}
	}
}
