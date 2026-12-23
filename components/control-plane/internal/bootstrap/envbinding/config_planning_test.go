package envbinding

import (
	"context"
	"errors"
	"reflect"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type planningConfigurationAuthorizer struct {
	seen []environmentconfig.ArtifactRef
	deny bool
}

func (a *planningConfigurationAuthorizer) AuthorizeArtifact(_ context.Context, _ identity.Principal, ref environmentconfig.ArtifactRef, action environmentconfig.Action) error {
	if a.deny {
		return environmentconfig.ErrForbidden
	}
	if action != environmentconfig.ActionUse {
		return environmentconfig.ErrInvalid
	}
	a.seen = append(a.seen, ref)
	return nil
}
func TestConfiguredPlanningReferencesUseExactAuthorizedVersions(t *testing.T) {
	t.Parallel()
	selection := &artifactruntime.Selection{EnvironmentID: "dev", Artifacts: []artifactruntime.Binding{{Kind: "skill", ID: "workspace_private:ws:skill:docs", Version: "2", TemplateVersion: "1"}, {Kind: "mcp", ID: "platform_public::mcp:tools", Version: "3", TemplateVersion: "1"}}}
	auth := &planningConfigurationAuthorizer{}
	skills, mcps, err := ConfiguredPlanningReferences(t.Context(), identity.Principal{SubjectID: "user"}, "ws", selection, auth)
	if err != nil || !reflect.DeepEqual(skills, []string{"docs@2"}) || !reflect.DeepEqual(mcps, []string{"tools@3"}) || len(auth.seen) != 2 || auth.seen[0].WorkspaceID != "ws" {
		t.Fatalf("references: %v %v %v", skills, mcps, err)
	}
	auth.deny = true
	if _, _, err := ConfiguredPlanningReferences(t.Context(), identity.Principal{}, "ws", selection, auth); !errors.Is(err, environmentconfig.ErrForbidden) {
		t.Fatal("unauthorized selection reached planner")
	}
	selection.Artifacts[0].ID = "different-identity"
	if _, _, err := ConfiguredPlanningReferences(t.Context(), identity.Principal{}, "ws", selection, auth); !errors.Is(err, environmentconfig.ErrInvalid) {
		t.Fatal("unrecognized identity accepted")
	}
}
