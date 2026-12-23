package agentsandbox

import (
	"context"
	"errors"

	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func (a *Adapter) reconcileWorkflowSource(ctx context.Context, handle sandbox.Handle, resource sandboxRead) error {
	record, err := decodeSourceRecord(resource.Metadata)
	if err != nil {
		return err
	}
	if !a.workflowRecordOwned(resource.Metadata, record) || !sourceSandboxMatches(resource, record, handle) || !a.sourceTemplateSeccompMatches(resource) {
		return errors.New("workflow source mismatch")
	}
	pod, err := a.firstSourcePod(ctx, resource, record.Binding)
	if err != nil || pod == nil {
		return err
	}
	if !a.sourceSeccompMatches(pod.Spec.Containers, pod.Spec.InitContainers) {
		return a.publishSourceObservationFailure(ctx, record, pod.Metadata.UID, errors.New("source Pod seccomp mismatch"))
	}
	if record.Phase == "consumer_bound" {
		if record.Binding.PodUID != pod.Metadata.UID {
			return errors.New("workflow source consumer changed")
		}
		return a.publishWorkspaceSource(ctx, record, "ready", "")
	}
	if err = workflowSourcePodSafe(*pod, resource, record.Binding); err != nil {
		return a.publishSourceObservationFailure(ctx, record, pod.Metadata.UID, err)
	}
	return a.bindAndPublishWorkflowConsumer(ctx, handle, resource, pod)
}
func (a *Adapter) bindAndPublishWorkflowConsumer(ctx context.Context, handle sandbox.Handle, resource sandboxRead, pod *sourcePod) error {
	record, err := a.mutateWorkflowSource(ctx, resource.Metadata.Name, func(current sandboxRead, value source.Record) (source.Record, error) {
		if !sourceSandboxMatches(current, value, handle) || !a.sourceTemplateSeccompMatches(current) {
			return value, errors.New("workflow source changed")
		}
		if value.Phase == "consumer_bound" && value.Binding.PodUID != pod.Metadata.UID {
			return value, errors.New("workflow source consumer changed")
		}
		value.Phase, value.Binding.PodUID = "consumer_bound", pod.Metadata.UID
		return value, nil
	})
	if err != nil {
		return err
	}
	return a.publishWorkspaceSource(ctx, record, "ready", "")
}
