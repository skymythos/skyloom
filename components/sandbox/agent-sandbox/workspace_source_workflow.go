package agentsandbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strconv"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox/internal/kubeworkload"
	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// reserveWorkflowSource 只给新建的审核镜像Task建立来源；已有无来源Sandbox不得补签。
// 随机nonce先随Sandbox创建持久化，丢响应重试读取原nonce而不是创建第二个消费资格。
func (a *Adapter) reserveWorkflowSource(ctx context.Context, spec sandbox.SandboxSpec, task *kubeworkload.Task, name, digest string) error {
	if !workflowSourceEligible(spec, task, a.workspaceSourceRunnerImages) {
		return nil
	}
	record, err := a.workflowSourceReservation(ctx, spec, task, name, digest)
	if err != nil || record.SchemaVersion == "" {
		return err
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if task.Annotations == nil {
		task.Annotations = map[string]string{}
	}
	task.Annotations[source.AnnotationKey] = string(raw)
	task.WorkspaceSource = &record.Binding
	task.RuntimeArgs = []string{"--runtime-dir=" + source.WorkflowRuntimeRoot}
	return nil
}

func (a *Adapter) workflowSourceReservation(ctx context.Context, spec sandbox.SandboxSpec, task *kubeworkload.Task, name, digest string) (source.Record, error) {
	var existing sandboxRead
	err := a.get(ctx, a.sandboxResourcePath(name), &existing)
	var record source.Record
	if err == nil {
		if existing.Metadata.Annotations[source.AnnotationKey] == "" {
			return source.Record{}, nil
		}
		record, err = decodeSourceRecord(existing.Metadata)
		if err != nil {
			return source.Record{}, err
		}
		if !a.workflowRecordOwned(existing.Metadata, record) || !workflowRequestMatches(record.Binding, spec, name, digest, task.Image) {
			return source.Record{}, errors.New("workflow source reservation mismatch")
		}
	} else if isNotFound(err) {
		var nonce [32]byte
		if _, err = rand.Read(nonce[:]); err != nil {
			return source.Record{}, err
		}
		record = source.Record{SchemaVersion: source.SchemaVersion, Phase: "sandbox_reserved", Binding: source.Binding{SourceKind: source.EphemeralWorkflow, ConsumerGeneration: workflowSourceGeneration(spec), Nonce: hex.EncodeToString(nonce[:]), InstallationID: a.installationID, ProviderInstanceID: a.providerInstanceID, OwnerID: spec.WorkspaceID, EnvironmentID: spec.TaskID, SandboxName: name, SpecDigest: digest, RunnerImage: task.Image}}
	} else {
		return source.Record{}, err
	}
	return record, nil
}

func workflowSourceEligible(spec sandbox.SandboxSpec, task *kubeworkload.Task, images []string) bool {
	return (spec.Purpose == "" || spec.Purpose == sandbox.PurposeTask) && spec.WorkspaceID != "" && spec.TaskID != "" &&
		workflowSourceGeneration(spec) != 0 && len(task.RuntimeArgs) == 0 && (len(task.RuntimeCommand) == 0 || reflect.DeepEqual(task.RuntimeCommand, []string{"/app/fusion-harness", "workflow"})) && slices.Contains(images, task.Image)
}

func workflowRequestMatches(binding source.Binding, spec sandbox.SandboxSpec, name, digest, image string) bool {
	return binding.SourceKind == source.EphemeralWorkflow && binding.OwnerID == spec.WorkspaceID && binding.EnvironmentID == spec.TaskID && binding.ConsumerGeneration == workflowSourceGeneration(spec) && sourceReservationMatches(binding, name, digest, image)
}

func (a *Adapter) workflowRecordOwned(metadata objectMetadata, record source.Record) bool {
	b := record.Binding
	return a.sourceMetadataOwned(metadata) && metadata.Name == b.SandboxName && metadata.UID != "" && metadata.ResourceVersion != "" &&
		workflowBindingOwned(record, a.installationID, a.providerInstanceID) && (b.SandboxUID == "" || b.SandboxUID == metadata.UID)
}
func workflowBindingOwned(record source.Record, installation, provider string) bool {
	b := record.Binding
	return b.SourceKind == source.EphemeralWorkflow && b.PVCName == "" && b.PVCUID == "" && record.Volume == nil &&
		b.InstallationID == installation && b.ProviderInstanceID == provider && b.OwnerID != "" && b.EnvironmentID != ""
}

func (a *Adapter) bindWorkflowSource(ctx context.Context, task kubeworkload.Task, handle sandbox.Handle) error {
	_, err := a.mutateWorkflowSource(ctx, handle.Properties["sandbox"], func(resource sandboxRead, record source.Record) (source.Record, error) {
		if record.Binding.Nonce != task.WorkspaceSource.Nonce || record.Binding.SpecDigest != string(handle.SpecDigest) || !sourceTemplateMatches(resource, record.Binding) || !a.sourceTemplateSeccompMatches(resource) {
			return record, errors.New("workflow source template mismatch")
		}
		if record.Phase == "sandbox_reserved" {
			record.Binding.SandboxUID, record.Phase = resource.Metadata.UID, "sandbox_bound"
		}
		return record, nil
	})
	return err
}

func (a *Adapter) mutateWorkflowSource(ctx context.Context, name string, change func(sandboxRead, source.Record) (source.Record, error)) (source.Record, error) {
	for attempt := range 5 {
		desired, err := a.changeWorkflowSource(ctx, name, change)
		if !isConflict(err) {
			return desired, err
		}
		if attempt < 4 {
			timer := time.NewTimer(100 * time.Millisecond << attempt)
			select {
			case <-ctx.Done():
				timer.Stop()
				return source.Record{}, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return source.Record{}, errors.New("workflow source CAS conflicted")
}
func (a *Adapter) changeWorkflowSource(ctx context.Context, name string, change func(sandboxRead, source.Record) (source.Record, error)) (source.Record, error) {
	var resource sandboxRead
	if err := a.get(ctx, a.sandboxResourcePath(name), &resource); err != nil {
		return source.Record{}, err
	}
	current, err := decodeSourceRecord(resource.Metadata)
	if err != nil {
		return current, err
	}
	if !a.workflowRecordOwned(resource.Metadata, current) {
		return current, errors.New("workflow source ownership mismatch")
	}
	desired, err := change(resource, current)
	if err != nil || reflect.DeepEqual(current, desired) {
		return desired, err
	}
	raw, err := json.Marshal(desired)
	if err != nil {
		return current, err
	}
	patch := map[string]any{"metadata": map[string]any{"uid": resource.Metadata.UID, "resourceVersion": resource.Metadata.ResourceVersion, "annotations": map[string]string{source.AnnotationKey: string(raw)}}}
	err = a.rawPatch(ctx, a.sandboxResourcePath(name), patch)
	if err == nil || a.workflowChangeObserved(ctx, name, desired) {
		return desired, nil
	}
	return current, err
}
func (a *Adapter) workflowChangeObserved(ctx context.Context, name string, desired source.Record) bool {
	var observed sandboxRead
	if a.get(ctx, a.sandboxResourcePath(name), &observed) != nil {
		return false
	}
	value, err := decodeSourceRecord(observed.Metadata)
	return err == nil && a.workflowRecordOwned(observed.Metadata, value) && reflect.DeepEqual(value, desired)
}

// workflowSourceGeneration 绑定CP冻结到Spec的实例代次；同Pod重试不能改变，新的空卷可使用下一代次。
func workflowSourceGeneration(spec sandbox.SandboxSpec) uint64 {
	result, found := 1, false
	for _, entry := range spec.Bootstrap.Runtime.Env {
		if entry.Name != "FUSION_TASK_RUNTIME_GENERATION" {
			continue
		}
		if found {
			return 0
		}
		found = true
		parsed, err := strconv.Atoi(entry.Value)
		if err != nil || parsed < 1 {
			return 0
		}
		result = parsed
	}
	return uint64(result)
}
