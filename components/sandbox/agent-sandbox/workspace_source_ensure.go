package agentsandbox

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox/internal/kuberest"
	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func (a *Adapter) ensureWorkspace(ctx context.Context, workspace sandbox.PersistentWorkspace) (sandbox.PersistentWorkspaceStatus, error) {
	if err := workspace.Validate(); err != nil {
		return sandbox.PersistentWorkspaceStatus{}, err
	}
	status, err := a.GetPersistentWorkspace(ctx, workspace.Reference)
	if err == nil {
		if workspace.Identity != "" && workspace.Identity != status.Identity {
			return sandbox.PersistentWorkspaceStatus{}, fmt.Errorf("persistent workspace identity changed")
		}
		if err := matchingBootstrapOwner(status, workspace); err != nil {
			return sandbox.PersistentWorkspaceStatus{}, err
		}
		if sandbox.LifecycleOperationVersion(ctx) != 0 {
			err = a.claimLifecycleResource(ctx, a.coreResourcePath("persistentvolumeclaims", workspace.Reference), "", "", status.Identity)
		}
		return status, err
	}
	if !isNotFound(err) {
		return status, fmt.Errorf("get persistent workspace: %w", err)
	}
	if workspace.Identity != "" {
		return status, fmt.Errorf("restore persistent workspace: %w", err)
	}
	return a.createWorkspaceCandidate(ctx, workspace)
}

func (a *Adapter) createWorkspaceCandidate(ctx context.Context, workspace sandbox.PersistentWorkspace) (sandbox.PersistentWorkspaceStatus, error) {
	var status sandbox.PersistentWorkspaceStatus
	candidate, err := a.candidateRecord(workspace)
	if err != nil {
		return status, err
	}
	labels := map[string]string{managedByLabel: "fusion", installationIDLabel: a.installationID}
	object := kuberest.PersistentVolumeClaimObject(workspace.Reference, labels, a.persistentWorkspaceStorageClassName)
	if workspace.SizeGiB > 0 {
		object["spec"].(map[string]any)["resources"] = map[string]any{"requests": map[string]string{"storage": fmt.Sprintf("%dGi", workspace.SizeGiB)}}
	}
	if candidate != nil {
		value, marshalErr := json.Marshal(candidate)
		if marshalErr != nil {
			return status, marshalErr
		}
		object["metadata"].(map[string]any)["annotations"] = map[string]string{source.AnnotationKey: string(value)}
	}
	postErr := a.post(ctx, a.coreResourcePath("persistentvolumeclaims"), object)
	status, err = a.GetPersistentWorkspace(ctx, workspace.Reference)
	if err != nil {
		return status, fmt.Errorf("read persistent workspace after ensure: %w", err)
	}
	if postErr != nil && !isConflict(postErr) && (candidate == nil || status.Bootstrap == nil || status.Bootstrap.Nonce != candidate.Binding.Nonce) {
		return status, fmt.Errorf("create persistent workspace PVC: %w", postErr)
	}
	status.Created = createdWorkspaceCandidate(status, candidate, postErr)
	return status, matchingBootstrapOwner(status, workspace)
}

func createdWorkspaceCandidate(status sandbox.PersistentWorkspaceStatus, candidate *source.Record, postErr error) bool {
	return postErr == nil && candidate != nil && status.Bootstrap != nil && status.Bootstrap.Nonce == candidate.Binding.Nonce
}

func matchingBootstrapOwner(status sandbox.PersistentWorkspaceStatus, workspace sandbox.PersistentWorkspace) error {
	if status.Bootstrap == nil || workspace.BootstrapOwnerID == "" {
		return nil
	}
	if status.Bootstrap.OwnerID != workspace.BootstrapOwnerID || status.Bootstrap.EnvironmentID != workspace.BootstrapEnvironmentID {
		return fmt.Errorf("workspace bootstrap owner mismatch")
	}
	return nil
}
