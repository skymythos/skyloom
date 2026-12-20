package application

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

func TestCultivationSkillPublicationChecksExactReference(t *testing.T) {
	t.Parallel()
	registry, err := capabilityregistry.New(capabilityregistry.NewMemory(), &managedAssetBlobs{values: map[string][]byte{}})
	if err != nil {
		t.Fatal(err)
	}
	publisher := employeeCultivationSkills{capabilities: registry}
	principal := profilePrincipal("owner")
	instance := employee.Instance{EmployeeID: "researcher", AuthoringWorkspaceID: "ws"}
	change := employee.CultivationChange{ID: "chg_citations", Title: "核对来源", After: "# 核对来源\n\n核对日期与出处。"}
	scope := employee.ExecutionScope{WorkspaceID: "ws"}
	private := instance
	private.AuthoringWorkspaceID = ""
	if _, err := publisher.PublishCultivationSkill(t.Context(), principal, private, change, scope); !errors.Is(err, employee.ErrForbidden) {
		t.Fatalf("private cultivation published into current workspace: %v", err)
	}
	ref, err := publisher.PublishCultivationSkill(t.Context(), principal, instance, change, scope)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		ref  employee.CapabilityRef
		want bool
	}{
		{name: "exact", ref: ref, want: true},
		{name: "legacy without asset id", ref: employee.CapabilityRef{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest}, want: true},
		{name: "wrong digest", ref: employee.CapabilityRef{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: "sha256:" + strings.Repeat("0", 64), AssetID: ref.AssetID}},
		{name: "wrong asset", ref: employee.CapabilityRef{Kind: ref.Kind, Name: ref.Name, Version: ref.Version, Digest: ref.Digest, AssetID: "missing"}},
		{name: "wrong name", ref: employee.CapabilityRef{Kind: ref.Kind, Name: "another-skill", Version: ref.Version, Digest: ref.Digest, AssetID: ref.AssetID}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			available, err := publisher.ResolveCultivationSkill(t.Context(), principal, scope, tc.ref)
			if err != nil || available != tc.want {
				t.Fatalf("available=%v want=%v error=%v", available, tc.want, err)
			}
		})
	}
}

func TestCompileCultivationSkillProducesValidReplayableBundle(t *testing.T) {
	t.Parallel()
	change := employee.CultivationChange{ID: "chg_sources", Title: "核对来源", After: "# 核对来源\n\n先列出引用，再归纳结论。"}
	bundle, err := compileCultivationSkill("employee-research-sources", change, "alice", "1.0.0")
	if err != nil {
		t.Fatalf("compile cultivation Skill: %v; report=%+v", err, bundle.Report.Errors)
	}
	if bundle.Metadata.Name != "employee-research-sources" || bundle.Metadata.Description != change.Title || bundle.Metadata.Version != "1.0.0" {
		t.Fatalf("metadata = %+v", bundle.Metadata)
	}
	compiler, err := skillbundle.New(skillbundle.DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	files, report := compiler.ReadZIP(bundle.Archive)
	if !report.Valid || len(files) != 2 {
		t.Fatalf("round-trip bundle report=%+v files=%d", report, len(files))
	}
	for _, file := range files {
		if file.Path == "SKILL.md" && !bytes.HasSuffix(file.Content, []byte(change.After)) {
			t.Fatal("Skill body changed during compilation")
		}
	}
	replay, err := compileCultivationSkill("employee-research-sources", change, "alice", "1.0.0")
	if err != nil || bundle.SHA256 != replay.SHA256 {
		t.Fatalf("same accepted suggestion must compile deterministically: %v", err)
	}
}
