package capabilityhttp

import (
	"context"
	"net/http"
	"testing"

	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type savingSkillWorkspace struct {
	fakeSkillWorkspace
	saved skillworkspace.SaveRequest
}

func (s *savingSkillWorkspace) Save(_ context.Context, _ identity.Principal, request skillworkspace.SaveRequest) (skillworkspace.Draft, error) {
	s.saved = request
	return skillworkspace.Draft{ID: request.CapabilityID, WorkspaceID: request.WorkspaceID, Scope: request.Scope, DisplayName: request.DisplayName, Revision: request.ExpectedRevision + 1}, nil
}

func TestSkillSaveUsesRegisteredRouteWithoutPublicationVersion(t *testing.T) {
	workspace := &savingSkillWorkspace{}
	handler := New(Config{SkillWorkspace: workspace})
	principal := identity.Principal{SubjectID: "author", WorkspaceIDs: []string{"team"}}
	body := `{"workspaceId":"team","capabilityId":"workspace_private:team:skill:review","scope":"public","displayName":"Review","expectedRevision":3}`
	result := assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/capability/skill-draft-save", body, principal, "save"), http.StatusOK, "ok")
	if workspace.saved.Scope != registry.ScopePublic || workspace.saved.ExpectedRevision != 3 || workspace.saved.WorkspaceID != "team" {
		t.Fatalf("save request = %#v", workspace.saved)
	}
	data, ok := result.Data.(map[string]any)
	if !ok || data["revision"] != float64(4) || data["workspaceId"] != "team" {
		t.Fatalf("save response = %#v", result.Data)
	}
	invalid := `{"workspaceId":"team","capabilityId":"review","scope":"public","expectedRevision":3,"version":"1.0.0"}`
	assertCapabilityEnvelope(t, serveCapability(handler, http.MethodPost, "/api/v1/capability/skill-draft-save", invalid, principal, "invalid"), http.StatusBadRequest, "http.invalid_request")
}
