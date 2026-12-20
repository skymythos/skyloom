package identity_test

import (
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"testing"
)

const legacyPublicWorkspaceID = "legacy-public-workspace"

func mustPublicWorkspaceID(t *testing.T, repository identity.Repository) string {
	t.Helper()
	workspaces, err := repository.ListWorkspaces(t.Context(), identity.DefaultOrganizationID, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, workspace := range workspaces {
		if workspace.Public {
			return workspace.ID
		}
	}
	t.Fatal("public workspace not found")
	return ""
}
