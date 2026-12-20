package systemskills

import (
	"slices"
	"testing"
)

func TestAuthoringSkillReturnsIsolatedBundleOutsideSandboxDefaults(t *testing.T) {
	first := AuthoringSkill()
	if first.Name != "skymythos-resource-authoring" || first.Version == "" || first.Digest == "" || len(first.Files) < 6 {
		t.Fatalf("unexpected authoring skill bundle: %+v", first)
	}
	requiredPaths := []string{
		"SKILL.md",
		"manifest.yaml",
		"references/employee.md",
		"references/managed_agent.md",
		"references/flow.md",
		"references/skill.md",
		"references/worknode.md",
	}
	var gotPaths []string
	for _, file := range first.Files {
		gotPaths = append(gotPaths, file.Path)
	}
	for _, req := range requiredPaths {
		if !slices.Contains(gotPaths, req) {
			t.Fatalf("missing required authoring SOP file %q in %v", req, gotPaths)
		}
	}
	if slices.Contains(gotPaths, "references/mcp.md") {
		t.Fatalf("unexpected references/mcp.md in authoring skill bundle: %v", gotPaths)
	}
	first.Files[0].Content[0] ^= 1
	second := AuthoringSkill()
	if first.Files[0].Content[0] == second.Files[0].Content[0] {
		t.Fatal("caller mutated underlying authoring skill payload")
	}
	for _, bundle := range Bundles() {
		if bundle.Name == first.Name {
			t.Fatalf("authoring skill %q must not be materialized as default sandbox bundle", bundle.Name)
		}
	}
}
