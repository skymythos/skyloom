package environmentconfig_test

import (
	"errors"
	"strings"
	"testing"

	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

func TestWorkspaceSelectionUsesExplicitCapabilitiesWithoutEnablingAll(t *testing.T) {
	s, repo := variableService(t)
	p := admin()
	env, err := s.SaveEnvironment(t.Context(), p, ec.SaveEnvironmentRequest{Environment: ec.Environment{WorkspaceID: "workspace", Name: "Legacy"}})
	if err != nil {
		t.Fatal(err)
	}
	selection := &artifactruntime.Selection{EnvironmentID: env.ID, Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: "30073965-48e4-4c74-ac60-66c792bade28", Version: "1.0.0"}}}
	if err = ec.AuthorizeRuntimeSelection(t.Context(), s, p, "workspace", selection); err != nil {
		t.Fatalf("legacy upgrade behavior %v", err)
	}
	env.Capabilities = []ec.Capability{}
	env, err = s.SaveEnvironment(t.Context(), p, ec.SaveEnvironmentRequest{Environment: env, ExpectedRevision: env.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if !env.CapabilitiesConfigured {
		t.Fatal("explicit empty list was lost")
	}
	if err = ec.AuthorizeRuntimeSelection(t.Context(), s, p, "workspace", selection); !errors.Is(err, ec.ErrForbidden) {
		t.Fatalf("explicit empty list opened all %v", err)
	}
	env.Capabilities = []ec.Capability{{Kind: "mcp", Ref: "mcp/30073965-48e4-4c74-ac60-66c792bade28@1.0.0"}, {Kind: "skill", Ref: "skill/00000000-0000-4000-8000-000000000001@1.0.0"}}
	env.Capabilities = append(env.Capabilities, ec.Capability{Kind: "mcp", Ref: "malformed-unused-legacy"})
	env.CapabilitiesConfigured = true
	if _, err = repo.SaveEnvironment(t.Context(), env, env.Revision); err != nil {
		t.Fatal(err)
	}
	if err = ec.AuthorizeRuntimeSelection(t.Context(), s, p, "workspace", selection); err != nil {
		t.Fatalf("exact selected capability %v", err)
	}
	selection.Artifacts[0].Version = "2.0.0"
	if err = ec.AuthorizeRuntimeSelection(t.Context(), s, p, "workspace", selection); !errors.Is(err, ec.ErrForbidden) {
		t.Fatalf("version mismatch %v", err)
	}
	selection.Artifacts[0].Version = "1.0.0"
	if err = ec.AuthorizeRuntimeSelection(t.Context(), s, p, "other-workspace", selection); !errors.Is(err, ec.ErrForbidden) {
		t.Fatalf("cross workspace selection %v", err)
	}
	// Personal use remains authorized by the selected artifact and personal connection, not the workspace list.
	personal, err := s.PersonalEnvironment(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	selection.EnvironmentID = personal.ID
	if err = ec.AuthorizeRuntimeSelection(t.Context(), s, p, "workspace", selection); err != nil {
		t.Fatalf("personal list unexpectedly constrained %v", err)
	}
}

func TestEmptySelectionIgnoresUnusedInvalidCapabilityEntries(t *testing.T) {
	env := ec.Environment{WorkspaceID: "workspace", CapabilitiesConfigured: true, Capabilities: []ec.Capability{{Ref: "unknown-old-record"}}}
	if err := ec.CheckEnvironmentCapabilities(env, nil); err != nil {
		t.Fatalf("unused capability rejected flow: %v", err)
	}
}

func TestWorkspaceSelectionRequiresExplicitListingForRemotePresetsAndSkills(t *testing.T) {
	s, _ := variableService(t)
	p := admin()
	remoteID := "30073965-48e4-4c74-ac60-66c792bade28"
	skillID := "00000000-0000-4000-8000-000000000001"
	catalog := &stubCatalog{known: map[string]ec.ResolvedCapability{
		capRef("mcp", remoteID, "1.0.0"):  {Name: "context7", Digest: strings.Repeat("b", 64)},
		capRef("skill", skillID, "1.0.0"): {Name: "notes", Digest: strings.Repeat("c", 64)},
	}}
	if err := s.SetCapabilityResolver(catalog); err != nil {
		t.Fatal(err)
	}
	env, err := s.SaveEnvironment(t.Context(), p, ec.SaveEnvironmentRequest{Environment: ec.Environment{WorkspaceID: "workspace", Name: "VIP-TEST", Capabilities: []ec.Capability{}}})
	if err != nil || !env.CapabilitiesConfigured {
		t.Fatalf("save empty env: %+v, %v", env, err)
	}
	remoteSelection := &artifactruntime.Selection{EnvironmentID: env.ID, Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: remoteID, Version: "1.0.0"}}}
	if err = ec.AuthorizeRuntimeSelection(t.Context(), s, p, "workspace", remoteSelection); !errors.Is(err, ec.ErrForbidden) {
		t.Fatalf("remote preset bypassed capability list: %v", err)
	}
	skillSelection := &artifactruntime.Selection{EnvironmentID: env.ID, Artifacts: []artifactruntime.Binding{{Kind: "skill", ID: skillID, Version: "1.0.0"}}}
	if err = ec.AuthorizeRuntimeSelection(t.Context(), s, p, "workspace", skillSelection); !errors.Is(err, ec.ErrForbidden) {
		t.Fatalf("skill bypassed capability list: %v", err)
	}
}
