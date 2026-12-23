package roleimhttp

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type identityStatusFixture struct {
	calls     int
	org, user string
	bound     bool
	err       error
}

func (f *identityStatusFixture) IdentityBound(_ context.Context, org, user string) (bool, error) {
	f.calls++
	f.org, f.user = org, user
	return f.bound, f.err
}

func TestIdentityStatusUsesCurrentOwnerAndWorkspaceOrganization(t *testing.T) {
	f := &identityStatusFixture{bound: true}
	h := NewIdentityStatus(f)
	p := identity.Principal{
		SubjectID:    "owner",
		Status:       identity.UserActive,
		WorkspaceIDs: []string{"workspace"},
		Memberships:  []identity.Membership{{UserID: "owner", WorkspaceID: "workspace", OrganizationID: "organization"}},
	}
	call := func(query string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/api/v1/role-im/identity/status?"+query, nil)
		r = r.WithContext(identity.WithPrincipal(r.Context(), p))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	w := call("workspaceId=workspace")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"bound":true`) || f.org != "organization" || f.user != "owner" {
		t.Fatalf("status: %d %s org=%s user=%s", w.Code, w.Body, f.org, f.user)
	}
	for _, q := range []string{"workspaceId=workspace&userId=other", "workspaceId=other"} {
		w = call(q)
		if w.Code < 400 || f.calls != 1 {
			t.Fatalf("forged scope: %d calls=%d", w.Code, f.calls)
		}
	}
}
