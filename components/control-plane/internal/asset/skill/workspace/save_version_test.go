package skillworkspace_test

import (
	"testing"

	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
)

func TestSaveRespectsDeclaredFrontmatterVersion(t *testing.T) {
	service, capabilities, _, author := savedSkillService(t)
	created, err := service.Create(t.Context(), author, skillworkspace.CreateRequest{
		Scope:       registry.ScopeWorkspace,
		WorkspaceID: "team",
		Name:        "versioned",
		DisplayName: "Versioned",
		Owner:       "Author",
	})
	if err != nil {
		t.Fatal(err)
	}
	updated, err := service.SaveFiles(t.Context(), author, skillworkspace.SaveFilesRequest{
		WorkspaceID:      "team",
		CapabilityID:     created.ID,
		Name:             "versioned",
		Scope:            registry.ScopeWorkspace,
		DisplayName:      "Versioned",
		Owner:            "Author",
		ExpectedRevision: created.Revision,
		Files: []skillworkspace.File{{
			Path: "SKILL.md",
			Data: []byte("---\nname: versioned\ndescription: Versioned\nversion: 1.2.3\n---\n\n# Versioned\n"),
			Mode: 0o644,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Save(t.Context(), author, skillworkspace.SaveRequest{
		WorkspaceID:      "team",
		CapabilityID:     updated.ID,
		ExpectedRevision: updated.Revision,
		Scope:            registry.ScopeWorkspace,
	}); err != nil {
		t.Fatal(err)
	}
	capValue, err := capabilities.GetManaged(t.Context(), author, registry.ScopeWorkspace, "team", registry.KindSkill, "versioned")
	if err != nil {
		t.Fatal(err)
	}
	if got := capValue.Tags["latest"]; got != "1.2.3" {
		t.Fatalf("latest = %q, want 1.2.3", got)
	}
}
