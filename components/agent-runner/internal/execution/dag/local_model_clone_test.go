package dagrun

import (
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	"testing"
)

func TestLocalCLIFlowAndSnapshotsDoNotShareFrozenIdentity(t *testing.T) {
	selection := &executionmanifest.LocalCLISelection{ProfileID: "profile", ProfileRevision: "frozen", ModelID: "native-model"}
	model := ModelSelection{Source: executionmanifest.ModelSourceLocalCLI, LocalCLI: selection}
	original := Flow{WorkNodes: []Stage{{ID: "work", ModelSelection: model}}}
	frozen := original.Clone()
	snapshot := NewSnapshot("task", frozen, TaskMetadata{Model: model})
	returned := snapshot.Clone()
	selection.ProfileRevision = "mutated-input"
	if frozen.WorkNodes[0].ModelSelection.LocalCLI.ProfileRevision != "frozen" || snapshot.Model.LocalCLI.ProfileRevision != "frozen" || returned.Model.LocalCLI.ProfileRevision != "frozen" {
		t.Fatal("input changed frozen flow or snapshots")
	}
	frozen.WorkNodes[0].ModelSelection.LocalCLI.ModelID = "changed-flow"
	returned.Model.LocalCLI.ModelID = "changed-returned-snapshot"
	if snapshot.Model.LocalCLI.ModelID != "native-model" || original.WorkNodes[0].ModelSelection.LocalCLI.ModelID != "native-model" {
		t.Fatal("cloned flow or returned snapshot changed retained identity")
	}
	second := snapshot.Clone()
	snapshot.Model.LocalCLI.ProfileID = "changed-retained-snapshot"
	if returned.Model.LocalCLI.ProfileID != "profile" || second.Model.LocalCLI.ProfileID != "profile" {
		t.Fatal("snapshot clones still share local profile")
	}
}
