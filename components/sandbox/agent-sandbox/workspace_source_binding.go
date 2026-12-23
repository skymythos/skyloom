package agentsandbox

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox/internal/kubeworkload"
	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func (a *Adapter) reserveWorkspaceSource(ctx context.Context, spec sandbox.SandboxSpec, task *kubeworkload.Task, name, digest string) error {
	if spec.PersistentWorkspace == nil {
		return a.reserveWorkflowSource(ctx, spec, task, name, digest)
	}
	workspace := spec.PersistentWorkspace
	tracked, err := a.workspaceSourceAdmission(ctx, spec, name, digest, task.Image)
	if err != nil || !tracked {
		return err
	}
	task.WorkspaceSourceDisabled = !slices.Contains(a.workspaceSourceRunnerImages, task.Image)
	record, err := a.mutateSourceRecord(ctx, workspace.Reference, func(claim sourceClaim, record source.Record) (source.Record, error) {
		if !matchingSourceInput(record.Binding, spec, a) || !sourceClaimUnrestored(claim) {
			return record, errors.New("workspace source input mismatch")
		}
		desired := record
		desired.Binding.SandboxName, desired.Binding.SpecDigest, desired.Binding.RunnerImage = name, digest, task.Image
		if record.Phase != "candidate" {
			if !reflect.DeepEqual(desired, record) {
				return record, errors.New("workspace source already reserved")
			}
			return record, nil
		}
		desired.Phase = "sandbox_reserved"
		return desired, nil
	})
	if err == nil {
		task.WorkspaceSource = &record.Binding
	}
	return err
}

func matchingSourceInput(binding source.Binding, spec sandbox.SandboxSpec, a *Adapter) bool {
	workspace := spec.PersistentWorkspace
	return binding.Nonce == workspace.BootstrapNonce && binding.OwnerID == spec.OwnerID && binding.OwnerID == workspace.BootstrapOwnerID &&
		binding.EnvironmentID == workspace.BootstrapEnvironmentID && binding.InstallationID == a.installationID && binding.ProviderInstanceID == a.providerInstanceID && binding.PVCUID != ""
}

func (a *Adapter) readWorkspaceSource(ctx context.Context, name string) (sourceClaim, source.Record, error) {
	var claim sourceClaim
	if err := a.get(ctx, a.coreResourcePath("persistentvolumeclaims", name), &claim); err != nil {
		return claim, source.Record{}, err
	}
	record, err := decodeSourceRecord(claim.Metadata.objectMetadata)
	if err == nil && !a.sourceOwned(claim.Metadata.objectMetadata, record) {
		err = errors.New("workspace source ownership mismatch")
	}
	return claim, record, err
}

func (a *Adapter) bindWorkspaceSource(ctx context.Context, task kubeworkload.Task, handle sandbox.Handle) error {
	if task.WorkspaceSource == nil {
		return nil
	}
	if task.WorkspaceSource.SourceKind == source.EphemeralWorkflow {
		return a.bindWorkflowSource(ctx, task, handle)
	}
	return a.bindPersistentWorkspaceSource(ctx, task, handle)
}

func (a *Adapter) bindPersistentWorkspaceSource(ctx context.Context, task kubeworkload.Task, handle sandbox.Handle) error {
	var resource sandboxRead
	if err := a.get(ctx, a.sandboxResourcePath(handle.Properties["sandbox"]), &resource); err != nil {
		return err
	}
	if resource.Metadata.UID == "" || resource.Metadata.Annotations[kubeworkload.SpecDigestKey] != string(handle.SpecDigest) || !sourceTaskTemplateMatches(resource, task) || !a.sourceTemplateSeccompMatches(resource) {
		return errors.New("workspace source Sandbox template mismatch")
	}
	_, err := a.mutateSourceRecord(ctx, task.WorkspaceSource.PVCName, func(_ sourceClaim, record source.Record) (source.Record, error) {
		expected := *task.WorkspaceSource
		expected.SandboxUID = resource.Metadata.UID
		if record.Phase == "consumer_bound" {
			expected.PodUID, expected.ConsumerGeneration = record.Binding.PodUID, record.Binding.ConsumerGeneration
		}
		if record.Phase != "sandbox_reserved" {
			if record.Binding != expected {
				return record, errors.New("workspace source Sandbox binding mismatch")
			}
			return record, nil
		}
		if record.Binding != *task.WorkspaceSource {
			return record, fmt.Errorf("workspace source reservation changed")
		}
		record.Binding, record.Phase = expected, "sandbox_bound"
		return record, nil
	})
	return err
}

func sourceTemplateMatches(resource sandboxRead, binding source.Binding) bool {
	var init map[string]any
	values := resource.Spec.PodTemplate.Spec.InitContainers
	if len(values) > 0 {
		init = values[0]
	}
	return init != nil && init["name"] == source.InitContainerName && init["image"] == binding.RunnerImage &&
		sourceStringSliceEqual(init["command"], []string{"/app/fusion-harness", "sandbox", "workspace-source-init"}) && sourceEnvironmentMatches(init["env"], binding.Nonce)
}

func sourceTaskTemplateMatches(resource sandboxRead, task kubeworkload.Task) bool {
	if !task.WorkspaceSourceDisabled {
		return sourceTemplateMatches(resource, *task.WorkspaceSource)
	}
	for _, container := range resource.Spec.PodTemplate.Spec.InitContainers {
		if container["name"] == source.InitContainerName {
			return false
		}
	}
	return true
}

func (a *Adapter) workspaceSourceAdmission(ctx context.Context, spec sandbox.SandboxSpec, name, digest, image string) (bool, error) {
	if spec.PersistentWorkspace == nil {
		return false, nil
	}
	claim, err := a.readPersistentWorkspaceMount(ctx, *spec.PersistentWorkspace)
	if err != nil {
		return false, err
	}
	if claim.Metadata.Annotations[source.AnnotationKey] == "" {
		if spec.PersistentWorkspace.BootstrapNonce != "" {
			return false, errors.New("workspace source candidate missing")
		}
		return false, nil
	}
	record, err := decodeSourceRecord(claim.Metadata.objectMetadata)
	if err != nil {
		return false, err
	}
	if !a.sourceRequestOwned(claim, record, spec) {
		return false, errors.New("workspace source admission mismatch")
	}
	if record.Phase != "candidate" && !sourceReservationMatches(record.Binding, name, digest, image) {
		return false, errors.New("workspace source already reserved")
	}
	return true, nil
}

func sourceReservationMatches(binding source.Binding, name, digest, image string) bool {
	return binding.SandboxName == name && binding.SpecDigest == digest && binding.RunnerImage == image
}

func (a *Adapter) sourceRequestOwned(claim sourceClaim, record source.Record, spec sandbox.SandboxSpec) bool {
	return a.sourceOwned(claim.Metadata.objectMetadata, record) && matchingSourceInput(record.Binding, spec, a) && (spec.Purpose == sandbox.PurposeDevelopment || spec.Purpose == sandbox.PurposeGroup)
}
