package roleimhttp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func ingressCall(h http.Handler, method, path, body, owner, _ string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/api/v1/role-im/"+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if owner != "" {
		r = r.WithContext(identity.WithPrincipal(r.Context(), identity.Principal{SubjectID: owner, Status: identity.UserActive}))
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

type runFixture struct {
	controls int
	owner    string
	q        RunControl
	err      error
}

func (f *runFixture) ListRuns(_ context.Context, p identity.Principal, _, _ string) ([]collaborationrun.RunStatus, error) {
	f.owner = p.SubjectID
	return []collaborationrun.RunStatus{}, f.err
}
func (f *runFixture) ControlRun(_ context.Context, p identity.Principal, q RunControl) error {
	f.controls++
	f.owner = p.SubjectID
	f.q = q
	return f.err
}
func TestRunsHandlerUsesAuthenticatedOwnerAndFixedErrors(t *testing.T) {
	f := &runFixture{}
	h := NewRuns(f)
	body := `{"workspaceId":"ws","conversationId":"conv","rootId":"root","revision":4,"action":"pause"}`
	if w := ingressCall(h, http.MethodPost, "runs/control", body, "", ""); w.Code != 401 || f.controls != 0 {
		t.Fatalf("anonymous: %d", w.Code)
	}
	if w := ingressCall(h, http.MethodPost, "runs/control", strings.TrimSuffix(body, "}")+`,"ownerId":"victim"}`, "owner", ""); w.Code != 400 || f.controls != 0 {
		t.Fatalf("forged: %d", w.Code)
	}
	if w := ingressCall(h, http.MethodPost, "runs/control", body, "owner", ""); w.Code != 200 || f.controls != 1 || f.owner != "owner" || f.q.Revision != 4 {
		t.Fatalf("control: %d %s %+v", w.Code, w.Body, f)
	}
	for _, tc := range []struct {
		err  error
		code int
	}{{collaborationrun.ErrForbidden, 403}, {collaborationrun.ErrConflict, 409}, {errors.New("private transport secret"), 503}} {
		f.err = tc.err
		w := ingressCall(h, http.MethodGet, "runs?workspaceId=ws&conversationId=conv", "", "owner", "")
		if w.Code != tc.code || strings.Contains(w.Body.String(), "private transport secret") {
			t.Fatalf("error: %d %s", w.Code, w.Body)
		}
	}
}
