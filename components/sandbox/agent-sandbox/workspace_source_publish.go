package agentsandbox

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"

	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
)

type sourcePublishedTrackerKey struct{}

func markSourcePublishedInContext(ctx context.Context) {
	if flag, ok := ctx.Value(sourcePublishedTrackerKey{}).(*bool); ok && flag != nil {
		*flag = true
	}
}

func (a *Adapter) publishVolumeFailure(ctx context.Context, record source.Record, podUID string, cause error) error {
	reason := cause.Error()
	if reason != "source_unsupported" && reason != "source_mismatch" {
		return cause
	}
	return a.publishSourceRejected(ctx, record, podUID, reason)
}

func (a *Adapter) publishSourceRejected(ctx context.Context, record source.Record, podUID, reason string) error {
	record.Binding.PodUID = podUID
	return a.publishWorkspaceSource(ctx, record, "unavailable", reason)
}

func (a *Adapter) publishWorkspaceSource(ctx context.Context, record source.Record, status, reason string) error {
	if status == "ready" && !sourceReadyRecord(record) {
		return fmt.Errorf("source_mismatch")
	}
	result := source.Result{SchemaVersion: source.SchemaVersion, Status: status, Reason: reason, Binding: record.Binding, Volume: record.Volume}
	value, err := json.Marshal(result)
	if err != nil {
		return err
	}
	name := source.ConfigMapPrefix + record.Binding.Nonce[:40]
	object := map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap", "immutable": true,
		"metadata": map[string]any{"name": name, "labels": map[string]string{managedByLabel: "fusion", installationIDLabel: a.installationID}, "ownerReferences": []ownerReference{sourceResultOwner(record.Binding)}},
		"data":     map[string]string{source.ProviderDataKey: string(value)},
	}
	postErr := a.post(ctx, a.coreResourcePath("configmaps"), object)
	if postErr == nil {
		markSourcePublishedInContext(ctx)
		return nil
	}
	var observed struct {
		Metadata  objectMetadata    `json:"metadata"`
		Immutable bool              `json:"immutable"`
		Data      map[string]string `json:"data"`
	}
	if err := a.get(ctx, a.coreResourcePath("configmaps", name), &observed); err != nil {
		return postErr
	}
	if !a.sourceResultOwned(observed.Metadata, name, record.Binding) || !observed.Immutable || !reflect.DeepEqual(observed.Data, map[string]string{source.ProviderDataKey: string(value)}) {
		return fmt.Errorf("source_mismatch")
	}
	markSourcePublishedInContext(ctx)
	return nil
}

func sourceReadyRecord(record source.Record) bool {
	binding := record.Binding
	if record.Phase != "consumer_bound" || binding.ConsumerGeneration == 0 {
		return false
	}
	if binding.SourceKind == source.EphemeralWorkflow {
		return workflowSourceReady(record)
	}
	if binding.SourceKind != "" || binding.ConsumerGeneration != 1 || record.Volume == nil {
		return false
	}
	values := []string{binding.Nonce, binding.InstallationID, binding.ProviderInstanceID, binding.OwnerID, binding.EnvironmentID, binding.PVCName, binding.PVCUID, binding.SandboxName, binding.SandboxUID, binding.SpecDigest, binding.PodUID, binding.RunnerImage}
	return !slices.Contains(values, "") && record.Volume.Valid()
}

func sourceResultOwner(binding source.Binding) ownerReference {
	if binding.SourceKind == source.EphemeralWorkflow {
		return ownerReference{APIVersion: "agents.x-k8s.io/v1beta1", Kind: "Sandbox", Name: binding.SandboxName, UID: binding.SandboxUID}
	}
	return ownerReference{APIVersion: "v1", Kind: "PersistentVolumeClaim", Name: binding.PVCName, UID: binding.PVCUID}
}
func (a *Adapter) sourceResultOwned(metadata objectMetadata, name string, binding source.Binding) bool {
	return metadata.Name == name && a.sourceMetadataOwned(metadata) && reflect.DeepEqual(metadata.OwnerReferences, []ownerReference{sourceResultOwner(binding)})
}
func workflowSourceReady(record source.Record) bool {
	b := record.Binding
	return record.Volume == nil && b.PVCName == "" && b.PVCUID == "" && !slices.Contains([]string{b.Nonce, b.InstallationID, b.ProviderInstanceID, b.OwnerID, b.EnvironmentID, b.SandboxName, b.SandboxUID, b.SpecDigest, b.PodUID, b.RunnerImage}, "")
}
