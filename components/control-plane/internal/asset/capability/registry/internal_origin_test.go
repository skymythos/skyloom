package capabilityregistry

import (
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

func TestSaveCurrentPersistsEmployeeInternalOriginFromManifestFile(t *testing.T) {
	r := newTestRegistry(t)
	p := identity.Principal{SubjectID: "author", WorkspaceIDs: []string{"engineering"}}
	req := currentBoundaryRequest()
	req.Name = "custom-method"
	req.CapabilityID = "workspace_private:engineering:skill:custom-method"
	req.Files = []skillbundle.File{
		{Path: "SKILL.md", Mode: 0o644, Content: []byte("---\nname: custom-method\ndescription: Method\n---\n\n# Method\n")},
		{Path: "manifest.yaml", Mode: 0o644, Content: []byte("apiVersion: fusion.io/v1alpha1\nkind: Skill\nmetadata:\n  name: custom-method\n  owner: author\n  version: 0.0.0-training.t123456\n  origin: employee_internal\n")},
	}
	saved, err := r.SaveCurrent(t.Context(), p, req)
	if err != nil {
		t.Fatalf("SaveCurrent failed: %v", err)
	}
	if saved.Tags["origin"] != "employee_internal" {
		t.Fatalf("tags.origin = %q, want employee_internal", saved.Tags["origin"])
	}
	if !IsEmployeeInternalSkill(saved) {
		t.Fatal("expected saved training skill to be identified as internal")
	}
}

func TestIsEmployeeInternalSkillMatchesHyphenatedCultivationAndOwnerPrefix(t *testing.T) {
	cases := []Capability{
		{Kind: KindSkill, Name: "employee-1234abcd-cultivation-aa11-bb22-cc"},
		{Kind: KindSkill, Name: "normal-skill", Owner: "employee:9999"},
	}
	for _, tc := range cases {
		if !IsEmployeeInternalSkill(tc) {
			t.Fatalf("expected internal match for %+v", tc)
		}
	}
}
