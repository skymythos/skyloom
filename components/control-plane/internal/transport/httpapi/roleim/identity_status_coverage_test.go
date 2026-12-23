package roleimhttp

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestIdentityStatusFailuresNeverReturnFalseSuccess(t *testing.T) {
	owner := identity.Principal{
		SubjectID:    "owner",
		Status:       identity.UserActive,
		WorkspaceIDs: []string{"workspace"},
		Memberships:  []identity.Membership{{UserID: "owner", WorkspaceID: "workspace", OrganizationID: "organization"}},
	}
	for _, tc := range []struct {
		name      string
		principal identity.Principal
		reader    IdentityStatusReader
		status    int
		called    bool
	}{
		{"missing identity", identity.Principal{}, &identityStatusFixture{}, 401, false},
		{"membership belongs to other user", identity.Principal{SubjectID: "owner", Status: identity.UserActive, WorkspaceIDs: []string{"workspace"}, Memberships: []identity.Membership{{UserID: "other", WorkspaceID: "workspace", OrganizationID: "organization"}}}, &identityStatusFixture{}, 403, false},
		{"membership lacks organization", identity.Principal{SubjectID: "owner", Status: identity.UserActive, WorkspaceIDs: []string{"workspace"}}, &identityStatusFixture{}, 403, false},
		{"reader unavailable", owner, nil, 503, false},
		{"inactive owner", owner, &identityStatusFixture{err: identity.ErrForbidden}, 403, true},
		{"backend down", owner, &identityStatusFixture{err: errors.New("db down")}, 503, true},
		{"unbound", owner, &identityStatusFixture{bound: false}, 200, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := NewIdentityStatus(tc.reader)
			r := httptest.NewRequest(http.MethodGet, "/api/v1/role-im/identity/status?workspaceId=workspace", nil)
			r = r.WithContext(identity.WithPrincipal(r.Context(), tc.principal))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("status=%d body=%s", w.Code, w.Body)
			}
			if tc.status != 200 && strings.Contains(w.Body.String(), `"bound":false`) {
				t.Fatalf("failure became unbound: %s", w.Body)
			}
			if f, ok := tc.reader.(*identityStatusFixture); ok && ((f.calls > 0) != tc.called || tc.called && f.user != "owner") {
				t.Fatalf("authority scope/calls: %+v", f)
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("identity status may be cached")
			}
		})
	}
}
