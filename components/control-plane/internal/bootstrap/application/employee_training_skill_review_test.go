package application

import (
	"errors"
	"fmt"
	"testing"
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/skillworkspacetest"
)

func trainingSkillReviewPublisher(t *testing.T, capability capabilityregistry.Capability, treeID string) *employeeFormationPublisher {
	t.Helper()
	metadata := capabilityregistry.NewMemory()
	if err := metadata.Store(t.Context(), capability, capabilityregistry.ExpectedRevisions{}); err != nil {
		t.Fatal(err)
	}
	registry, err := capabilityregistry.New(metadata, &managedAssetBlobs{values: map[string][]byte{}})
	if err != nil {
		t.Fatal(err)
	}
	trees := skillworkspacetest.NewMemoryRepository()
	_, err = trees.Store(t.Context(), skillworkspace.Draft{
		ID: treeID, Scope: capability.Scope, WorkspaceID: capability.WorkspaceID,
		OwnerUserID: capability.OwnerUserID, Owner: capability.Owner, Name: capability.Name,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := skillworkspace.New(trees, registry)
	if err != nil {
		t.Fatal(err)
	}
	return &employeeFormationPublisher{capabilities: registry, skillWorkspace: workspace}
}

func trainingSkillReviewCapability() capabilityregistry.Capability {
	return capabilityregistry.Capability{
		ID: "workspace_private:ws:skill:trained-method", Scope: capabilityregistry.ScopeWorkspace,
		WorkspaceID: "ws", OwnerUserID: "owner", Owner: "owner", Kind: capabilityregistry.KindSkill,
		Name: "trained-method", Tags: map[string]string{"latest": "0.0.0-saved.digest"},
		Releases: []capabilityregistry.Release{{Version: "0.0.0-saved.digest", SHA256: "digest"}},
	}
}

func TestTrainingSkillReviewRejectsMismatchedRegistryAndTreeIdentity(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name   string
		treeID string
		want   error
	}{
		{name: "matching_identity", treeID: "workspace_private:ws:skill:trained-method"},
		{name: "different_identity", treeID: "workspace_private:ws:skill:another-identity", want: employee.ErrRevisionConflict},
	} {
		t.Run(test.name, func(t *testing.T) {
			current := trainingSkillReviewCapability()
			publisher := trainingSkillReviewPublisher(t, current, test.treeID)
			target, err := publisher.trainingFileTarget(t.Context(), profilePrincipal("owner"), "ws", current.Name)
			if !errors.Is(err, test.want) {
				t.Fatalf("read training target: got %v, want %v; target=%+v", err, test.want, target)
			}
			if target.current.ID != current.ID || target.tree.ID != test.treeID {
				t.Fatalf("identity fixture was not read: %+v", target)
			}
		})
	}
}

func TestTrainingSkillReviewRejectsUnpublishedTree(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"active", "yanked", "deleted"} {
		t.Run(state, func(t *testing.T) {
			current := trainingSkillReviewCapability()
			if state == "yanked" {
				at := time.Unix(1, 0)
				current.Releases[0].YankedAt = &at
			}
			current.Deleted = state == "deleted"
			publisher := trainingSkillReviewPublisher(t, current, current.ID)
			principal := profilePrincipal("owner")
			summaries, err := publisher.skillWorkspace.List(t.Context(), principal, skillworkspace.ListRequest{WorkspaceID: "ws"})
			if err != nil || len(summaries) != 1 || summaries[0].Unpublished != (state != "active") {
				t.Fatalf("unpublished fixture: %+v, %v", summaries, err)
			}
			tree, err := publisher.trainingSkillTree(t.Context(), principal, "ws", current.Name)
			if state == "active" {
				if err != nil || tree.ID != current.ID {
					t.Fatalf("active training tree: %+v, %v", tree, err)
				}
				return
			}
			if !errors.Is(err, employee.ErrRevisionConflict) || tree.ID != "" {
				t.Fatalf("unpublished training tree accepted: %+v, %v", tree, err)
			}
		})
	}
}

func TestTrainingSkillReviewRejectsStaleOrDraftArtifact(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"current", "latest_changed", "draft_present", "release_missing", "release_yanked"} {
		t.Run(state, func(t *testing.T) {
			current := trainingSkillReviewCapability()
			var want error
			switch state {
			case "latest_changed":
				current.Tags["latest"] = "0.0.0-saved.newer"
				want = employee.ErrRevisionConflict
			case "draft_present":
				current.Draft = &capabilityregistry.Draft{Revision: 1}
				want = employee.ErrRevisionConflict
			case "release_missing":
				current.Releases = []capabilityregistry.Release{{Version: "0.0.0-saved.older", SHA256: "older"}}
				want = employee.ErrUnavailable
			case "release_yanked":
				at := time.Unix(1, 0)
				current.Releases[0].YankedAt = &at
				want = employee.ErrUnavailable
			}
			artifact, err := savedTrainingSkillArtifact(current, "0.0.0-saved.digest", "digest")
			if !errors.Is(err, want) {
				t.Fatalf("saved artifact: %+v, got %v, want %v", artifact, err, want)
			}
			if want != nil {
				if artifact != (employeelearning.Artifact{}) {
					t.Fatalf("rejected snapshot leaked an artifact: %+v", artifact)
				}
				return
			}
			if artifact.ID != current.ID || artifact.IsDraft || artifact.Digest != "sha256:digest" {
				t.Fatalf("valid current snapshot rejected or changed: %+v", artifact)
			}
		})
	}
}

func TestTrainingSkillReviewMapsWorkspaceAndRegistryErrors(t *testing.T) {
	t.Parallel()
	unknown := errors.New("storage unavailable")
	for _, test := range []struct {
		name   string
		source error
		want   error
	}{
		{name: "workspace_revision", source: skillworkspace.ErrRevisionConflict, want: employee.ErrRevisionConflict},
		{name: "registry_revision", source: capabilityregistry.ErrRevisionConflict, want: employee.ErrRevisionConflict},
		{name: "workspace_forbidden", source: skillworkspace.ErrForbidden, want: employee.ErrForbidden},
		{name: "registry_forbidden", source: capabilityregistry.ErrForbidden, want: employee.ErrForbidden},
		{name: "workspace_invalid", source: skillworkspace.ErrInvalid, want: employee.ErrInvalid},
		{name: "registry_invalid", source: capabilityregistry.ErrInvalid, want: employee.ErrInvalid},
		{name: "unknown", source: unknown, want: unknown},
	} {
		t.Run(test.name, func(t *testing.T) {
			wrapped := fmt.Errorf("save training method: %w", test.source)
			if got := trainingSkillSaveError(wrapped); !errors.Is(got, test.want) {
				t.Fatalf("training save error: got %v, want %v", got, test.want)
			}
		})
	}
	if err := trainingSkillSaveError(nil); err != nil {
		t.Fatalf("nil error changed: %v", err)
	}
}
