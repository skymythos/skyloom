package identityhttp

import (
	"context"
	"errors"
	"net/http"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func (f *fakeOrganizations) ListWorkspaceMemberDirectory(_ context.Context, principal iam.Principal, workspaceID string) ([]iam.WorkspaceDirectoryMember, error) {
	if workspaceID == "workspace-broken" {
		return nil, errors.New("database unavailable")
	}
	if !principal.CanAccessWorkspace(workspaceID) {
		return nil, iam.ErrForbidden
	}
	return []iam.WorkspaceDirectoryMember{{UserID: "member-1", DisplayName: "Member", Kind: iam.UserKindHuman, Status: iam.UserActive}}, nil
}

func TestWorkspaceMemberDirectoryHTTPContract(t *testing.T) {
	t.Parallel()
	handler := New(Config{Organizations: &fakeOrganizations{}})
	member := iam.Principal{SubjectID: "member-1", Memberships: []iam.Membership{{WorkspaceID: "workspace-a", Role: iam.WorkspaceViewer}, {WorkspaceID: "workspace-broken", Role: iam.WorkspaceViewer}}}
	path := "/api/v1/workspace-access/member-directory"

	body := assertEnvelope(t, serve(handler, http.MethodGet, path+"?workspaceId=workspace-a", "", member), http.StatusOK, "ok")
	rows, ok := body.Data.([]any)
	if !ok || len(rows) != 1 {
		t.Fatalf("directory data = %#v", body.Data)
	}
	row := rows[0].(map[string]any)
	if len(row) != 4 || row["userId"] != "member-1" || row["displayName"] != "Member" || row["kind"] != "human" || row["status"] != "active" {
		t.Fatalf("directory row = %#v", row)
	}

	assertEnvelope(t, serve(handler, http.MethodGet, path+"?workspaceId=workspace-b", "", member), http.StatusForbidden, "auth.forbidden")
	assertEnvelope(t, serve(handler, http.MethodGet, path+"?workspaceId=workspace-a", "", iam.Principal{}), http.StatusUnauthorized, "auth.unauthenticated")
	assertEnvelope(t, serve(handler, http.MethodGet, path, "", member), http.StatusBadRequest, "http.invalid_request")
	assertEnvelope(t, serve(handler, http.MethodPost, path+"?workspaceId=workspace-a", "", member), http.StatusMethodNotAllowed, "http.method_not_allowed")
	assertEnvelope(t, serve(handler, http.MethodGet, path+"?workspaceId=workspace-broken", "", member), http.StatusInternalServerError, "identity.operation_failed")
	assertEnvelope(t, serve(New(Config{}), http.MethodGet, path+"?workspaceId=workspace-a", "", member), http.StatusServiceUnavailable, "identity.unavailable")
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/workspace-access/unknown", "", member), http.StatusNotFound, "http.not_found")
}
