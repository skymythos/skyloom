package application

import (
	"context"
	"errors"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/skillworkspacetest"
)

func TestTrainingFilesSaveEditableCurrentSnapshotAndRejectLaterChanges(t *testing.T) {
	t.Parallel()
	ctx, p := t.Context(), profilePrincipal("owner")
	p.WorkspaceIDs = append(p.WorkspaceIDs, "consumer")
	registry, err := capabilityregistry.New(capabilityregistry.NewMemory(), &managedAssetBlobs{values: map[string][]byte{}})
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := skillworkspace.New(skillworkspacetest.NewMemoryRepository(), registry)
	if err != nil {
		t.Fatal(err)
	}
	publisher := &employeeFormationPublisher{capabilities: registry, skillWorkspace: workspace}
	f := employeelearning.Formation{ID: "training-operation", Request: employeelearning.FormRequest{EmployeeID: "target", WorkspaceID: "consumer", Name: "训练方法", Intent: "核对结果"}}
	source := []employee.CapabilityRef{}
	_, bundle, err := compileTrainingSkill(p, f, nil, "trained-method", trainingVersion(f))
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := publisher.saveTrainingFiles(ctx, p, f, "ws", source, bundle)
	if err != nil || artifact.IsDraft || artifact.Version == "" || artifact.Digest != "sha256:"+bundle.SHA256 {
		t.Fatalf("save current Skill: %+v %v", artifact, err)
	}
	tree, err := workspace.Get(ctx, p, skillworkspace.GetRequest{WorkspaceID: "ws", CapabilityID: artifact.ID})
	if err != nil || tree.Scope != capabilityregistry.ScopeWorkspace || tree.WorkspaceID != "ws" || len(tree.Files) != 2 {
		t.Fatalf("source workspace tree: %+v %v", tree, err)
	}
	replay, err := publisher.saveTrainingFiles(ctx, p, f, "ws", source, bundle)
	if err != nil || replay != artifact {
		t.Fatalf("saved snapshot replay: %+v %v", replay, err)
	}
	replayedTree, err := workspace.Get(ctx, p, skillworkspace.GetRequest{WorkspaceID: "ws", CapabilityID: artifact.ID})
	if err != nil || replayedTree.Revision != tree.Revision {
		t.Fatalf("replay rewrote tree: %+v %v", replayedTree, err)
	}
	foreign := p
	foreign.SubjectID = "another-author"
	if _, err = publisher.saveTrainingFiles(ctx, foreign, f, "ws", source, bundle); !errors.Is(err, employee.ErrForbidden) {
		t.Fatalf("foreign owned Skill: %v", err)
	}
	for i := range tree.Files {
		if tree.Files[i].Path == "SKILL.md" {
			tree.Files[i].Data = append(tree.Files[i].Data, []byte("\n人工新增内容\n")...)
		}
	}
	if _, err = workspace.SaveFiles(ctx, p, skillworkspace.SaveFilesRequest{WorkspaceID: "ws", CapabilityID: tree.ID, Name: tree.Name, Scope: tree.Scope, DisplayName: tree.DisplayName, Owner: tree.Owner, Files: tree.Files, ExpectedRevision: tree.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err = publisher.saveTrainingFiles(ctx, p, f, "ws", source, bundle); !errors.Is(err, employee.ErrRevisionConflict) {
		t.Fatalf("overwrote later manual edit: %v", err)
	}
}

type trainingSkillRegistryFailure struct {
	capabilityregistry.MetadataRepository
	failure error
}

func (r *trainingSkillRegistryFailure) Store(ctx context.Context, value capabilityregistry.Capability, expected capabilityregistry.ExpectedRevisions) error {
	if r.failure != nil {
		return r.failure
	}
	return r.MetadataRepository.Store(ctx, value, expected)
}

func TestTrainingFilesRecoverRuntimeSaveFailureWithoutRewritingTree(t *testing.T) {
	t.Parallel()
	ctx, p := t.Context(), profilePrincipal("owner")
	metadata := &trainingSkillRegistryFailure{MetadataRepository: capabilityregistry.NewMemory(), failure: employee.ErrUnavailable}
	registry, err := capabilityregistry.New(metadata, &managedAssetBlobs{values: map[string][]byte{}})
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := skillworkspace.New(skillworkspacetest.NewMemoryRepository(), registry)
	if err != nil {
		t.Fatal(err)
	}
	publisher := &employeeFormationPublisher{capabilities: registry, skillWorkspace: workspace}
	f := employeelearning.Formation{ID: "operation", Request: employeelearning.FormRequest{EmployeeID: "target", WorkspaceID: "ws", Name: "训练方法", Intent: "核对结果"}}
	_, bundle, err := compileTrainingSkill(p, f, nil, "trained-method", trainingVersion(f))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = publisher.saveTrainingFiles(ctx, p, f, "ws", nil, bundle); !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("runtime save failure hidden: %v", err)
	}
	tree, err := publisher.trainingSkillTree(ctx, p, "ws", bundle.Metadata.Name)
	if err != nil || tree.ID == "" || tree.Revision != 1 {
		t.Fatalf("saved recovery tree: %+v %v", tree, err)
	}
	metadata.failure = nil
	artifact, err := publisher.saveTrainingFiles(ctx, p, f, "ws", nil, bundle)
	if err != nil || artifact.IsDraft || artifact.ID != tree.ID {
		t.Fatalf("runtime recovery: %+v %v", artifact, err)
	}
	recoveredTree, err := publisher.trainingSkillTree(ctx, p, "ws", bundle.Metadata.Name)
	if err != nil || recoveredTree.Revision != tree.Revision {
		t.Fatalf("recovery rewrote editable tree: %+v %v", recoveredTree, err)
	}
	current, err := registry.GetManaged(ctx, p, capabilityregistry.ScopeWorkspace, "ws", capabilityregistry.KindSkill, bundle.Metadata.Name)
	if err != nil || len(current.Releases) != 1 || current.Tags["latest"] != artifact.Version {
		t.Fatalf("recovery duplicated snapshot: %+v %v", current, err)
	}
}
