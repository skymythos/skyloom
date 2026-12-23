package taskruntime

import (
	"context"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type materialDeciderFixture struct {
	workReaderFixture
	decision nativereport.MaterialDecision
}

func TestMaterialDecisionRejectsMissingScopeAndUnavailableCapability(t *testing.T) {
	valid := `{"workspaceId":"w","workId":"work","inputId":"input","expectedRevision":2,"commandId":"receipt","action":"retry"}`
	for _, tc := range []struct {
		body     string
		services Services
		want     int
	}{
		{strings.Replace(valid, `"retry"`, `"unknown"`, 1), Services{Works: &materialDeciderFixture{}}, 400},
		{strings.Replace(valid, `"w"`, `"foreign"`, 1), Services{Works: &materialDeciderFixture{}}, 403},
		{valid, Services{Works: &workReaderFixture{}}, 503},
	} {
		w := httptest.NewRecorder()
		New(tc.services).ServeHTTP(w, authenticatedRequest(http.MethodPost, "/api/v1/work/material-decision", []byte(tc.body)))
		if w.Code != tc.want {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

func (f *materialDeciderFixture) DecideWorkMaterials(_ context.Context, p iam.Principal, q nativereport.MaterialDecision) (nativereport.Work, error) {
	f.principal = p
	f.decision = q
	return nativereport.Work{ID: q.WorkID}, f.err
}

func TestMaterialDecisionUsesAuthenticatedInitiatorAndRejectsActorSpoofing(t *testing.T) {
	body := `{"workspaceId":"w","workId":"work","inputId":"input","expectedRevision":2,"commandId":"receipt","action":"accept_partial"}`
	f := &materialDeciderFixture{}
	h := New(Services{Works: f})
	w := httptest.NewRecorder()
	r := authenticatedRequest(http.MethodPost, "/api/v1/work/material-decision", []byte(body))
	h.ServeHTTP(w, r)
	p, _ := iam.PrincipalFromContext(r.Context())
	if w.Code != 200 || f.principal.SubjectID != p.SubjectID || f.decision.InputID != "input" {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, tc := range []struct {
		payload string
		err     error
		want    int
	}{
		{body, nativereport.ErrForbidden, 403}, {body, nativereport.ErrConflict, 409}, {strings.Replace(body, `"action"`, `"ownerId":"other","action"`, 1), nil, 400},
	} {
		f.err = tc.err
		w = httptest.NewRecorder()
		h.ServeHTTP(w, authenticatedRequest(http.MethodPost, "/api/v1/work/material-decision", []byte(tc.payload)))
		if w.Code != tc.want {
			t.Fatal(w.Code, tc.want, w.Body.String())
		}
	}
}
