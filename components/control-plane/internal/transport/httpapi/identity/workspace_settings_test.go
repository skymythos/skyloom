package identityhttp

import (
	"net/http"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
)

func TestWorkspaceSettingsHTTPEnforcesTargetRoleAndStrictMetadata(t *testing.T) {
	repository := identitytest.NewMemoryRepository()
	if err := repository.CreateWorkspace(t.Context(), iam.Workspace{ID: "a", OrganizationID: "organization", Name: "Team", Region: "local", Status: "active", Revision: 1}); err != nil {
		t.Fatal(err)
	}
	handler := New(Config{Organizations: iam.NewService(repository)})
	admin := iam.Principal{SubjectID: "admin", Memberships: []iam.Membership{{WorkspaceID: "a", Role: iam.WorkspaceAdmin}, {WorkspaceID: "b", Role: iam.WorkspaceMember}}, Roles: []iam.Role{iam.RoleWorkspaceAdmin}}
	result := serve(handler, http.MethodGet, "/api/v1/workspace/get?workspaceId=a", "", admin)
	assertEnvelope(t, result, http.StatusOK, "ok")
	result = serve(handler, http.MethodGet, "/api/v1/workspace/get?workspaceId=b", "", admin)
	assertEnvelope(t, result, http.StatusForbidden, "auth.forbidden")
	result = serve(handler, http.MethodPost, "/api/v1/workspace/update", `{"workspaceId":"a","name":"Changed","description":"Shared","expectedRevision":1}`, admin)
	data := assertEnvelope(t, result, http.StatusOK, "ok").Data.(map[string]any)
	if data["description"] != "Shared" || data["revision"] != float64(2) {
		t.Fatalf("update %#v", data)
	}
	result = serve(handler, http.MethodPost, "/api/v1/workspace/update", `{"workspaceId":"a","name":"Changed","description":"Shared","expectedRevision":1}`, admin)
	assertEnvelope(t, result, http.StatusConflict, "identity.conflict")
	result = serve(handler, http.MethodPost, "/api/v1/workspace/update", `{"workspaceId":"a","name":"Changed","description":"Shared","expectedRevision":2,"region":"remote"}`, admin)
	assertEnvelope(t, result, http.StatusBadRequest, "http.invalid_request")
}
