package agentsandbox

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox/internal/kubeworkload"
	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func sourceClaimName(resource sandboxRead) string {
	inits := resource.Spec.PodTemplate.Spec.InitContainers
	if len(inits) == 0 || inits[0]["name"] != source.InitContainerName {
		return ""
	}
	for _, volume := range resource.Spec.PodTemplate.Spec.Volumes {
		if volume["name"] == "workspace" {
			claim, _ := volume["persistentVolumeClaim"].(map[string]any)
			name, _ := claim["claimName"].(string)
			return name
		}
	}
	return ""
}

const maxPublishedWorkspaceSources = 4096

func workspaceSourcePublishKey(handle sandbox.Handle, resource sandboxRead) string {
	ip := firstRoutableIP(resource.Status.PodIPs)
	if handle.Properties["sandbox"] == "" || resource.Metadata.UID == "" || ip == "" {
		return ""
	}
	return handle.Properties["sandbox"] + "\x00" + resource.Metadata.UID + "\x00" + resource.Metadata.Annotations[kubeworkload.SpecDigestKey] + "\x00" + ip
}

func hasPublishedWorkspaceSource(a *Adapter, key string) bool {
	if a == nil || key == "" {
		return false
	}
	a.publishedSourcesMu.Lock()
	defer a.publishedSourcesMu.Unlock()
	_, ok := a.publishedSources[key]
	return ok
}

func recordPublishedWorkspaceSource(a *Adapter, key string) {
	if a == nil || key == "" {
		return
	}
	a.publishedSourcesMu.Lock()
	defer a.publishedSourcesMu.Unlock()
	if a.publishedSources == nil || len(a.publishedSources) >= maxPublishedWorkspaceSources {
		a.publishedSources = make(map[string]struct{})
	}
	a.publishedSources[key] = struct{}{}
}

func clearPublishedWorkspaceSource(a *Adapter, sandboxName string) {
	if a == nil || sandboxName == "" {
		return
	}
	prefix := sandboxName + "\x00"
	a.publishedSourcesMu.Lock()
	defer a.publishedSourcesMu.Unlock()
	for k := range a.publishedSources {
		if strings.HasPrefix(k, prefix) {
			delete(a.publishedSources, k)
		}
	}
}

func (a *Adapter) reconcileWorkspaceSource(ctx context.Context, handle sandbox.Handle, resource sandboxRead) error {
	isReady := ready(resource.Status.Conditions)
	key := workspaceSourcePublishKey(handle, resource)
	if isReady && hasPublishedWorkspaceSource(a, key) {
		return nil
	}
	published := false
	ctx = context.WithValue(ctx, sourcePublishedTrackerKey{}, &published)
	var err error
	if resource.Metadata.Annotations[source.AnnotationKey] != "" {
		err = a.reconcileWorkflowSource(ctx, handle, resource)
	} else {
		err = a.reconcilePersistentWorkspaceSource(ctx, handle, resource)
	}
	if err == nil && published && isReady && key != "" {
		recordPublishedWorkspaceSource(a, key)
	}
	return err
}

func (a *Adapter) reconcilePersistentWorkspaceSource(ctx context.Context, handle sandbox.Handle, resource sandboxRead) error {
	name := sourceClaimName(resource)
	if name == "" {
		return nil
	}
	claim, record, err := a.readWorkspaceSource(ctx, name)
	if err != nil {
		return err
	}
	if !sourceSandboxMatches(resource, record, handle) || !a.sourceTemplateSeccompMatches(resource) {
		return fmt.Errorf("source_mismatch")
	}
	pod, err := a.firstSourcePod(ctx, resource, record.Binding)
	if err != nil || pod == nil {
		return err
	}
	if !a.sourceSeccompMatches(pod.Spec.Containers, pod.Spec.InitContainers) {
		return a.publishSourceObservationFailure(ctx, record, pod.Metadata.UID, errors.New("source Pod seccomp mismatch"))
	}
	if err := sourcePodSafe(*pod, record.Binding); err != nil {
		return a.publishSourceObservationFailure(ctx, record, pod.Metadata.UID, err)
	}
	volume, err := a.workspaceSourceVolume(ctx, claim, *pod)
	if err != nil {
		return a.publishVolumeFailure(ctx, record, pod.Metadata.UID, err)
	}
	if volume == nil {
		return nil
	}
	record, err = a.bindSourceConsumer(ctx, resource, handle, record, pod.Metadata.UID, volume)
	if err != nil {
		return err
	}
	return a.publishWorkspaceSource(ctx, record, "ready", "")
}

func (a *Adapter) publishSourceObservationFailure(ctx context.Context, record source.Record, podUID string, err error) error {
	if errors.Is(err, errSourceObservationPending) {
		return nil
	}
	return a.publishSourceRejected(ctx, record, podUID, "source_unsupported")
}

func (a *Adapter) bindSourceConsumer(ctx context.Context, resource sandboxRead, handle sandbox.Handle, initial source.Record, podUID string, volume *source.Volume) (source.Record, error) {
	return a.mutateSourceRecord(ctx, initial.Binding.PVCName, func(_ sourceClaim, record source.Record) (source.Record, error) {
		if !sourceSandboxMatches(resource, record, handle) || !a.sourceTemplateSeccompMatches(resource) {
			return record, fmt.Errorf("source_mismatch")
		}
		if record.Phase == "consumer_bound" {
			if record.Binding.PodUID != podUID || record.Binding.ConsumerGeneration != 1 || !reflect.DeepEqual(record.Volume, volume) {
				return record, fmt.Errorf("source_mismatch")
			}
			return record, nil
		}
		record.Phase, record.Binding.PodUID, record.Binding.ConsumerGeneration, record.Volume = "consumer_bound", podUID, 1, volume
		return record, nil
	})
}

func sourceSandboxMatches(resource sandboxRead, record source.Record, handle sandbox.Handle) bool {
	binding := record.Binding
	return (record.Phase == "sandbox_bound" || record.Phase == "consumer_bound") && binding.SandboxName == resource.Metadata.Name && binding.SandboxUID == resource.Metadata.UID && binding.SpecDigest == resource.Metadata.Annotations[kubeworkload.SpecDigestKey] && binding.SpecDigest == string(handle.SpecDigest) && sourceTemplateMatches(resource, binding)
}

func (a *Adapter) firstSourcePod(ctx context.Context, resource sandboxRead, binding source.Binding) (*sourcePod, error) {
	var list struct {
		Items []sourcePod `json:"items"`
	}
	selector := taskIDLabel + "=" + resource.Metadata.Labels[taskIDLabel] + "," + installationIDLabel + "=" + a.installationID
	if err := a.get(ctx, a.coreResourcePath("pods")+"?labelSelector="+url.QueryEscape(selector), &list); err != nil {
		return nil, err
	}
	var selected *sourcePod
	for index := range list.Items {
		pod := &list.Items[index]
		for _, owner := range pod.Metadata.OwnerReferences {
			if !owner.Controller || owner.UID != binding.SandboxUID {
				continue
			}
			if selected != nil {
				return nil, fmt.Errorf("source_mismatch")
			}
			if !a.sourcePodLabels(*pod, resource, binding) {
				return nil, fmt.Errorf("source_mismatch")
			}
			selected = pod
		}
	}
	return selected, nil
}

func (a *Adapter) sourcePodLabels(pod sourcePod, resource sandboxRead, binding source.Binding) bool {
	return a.sourceMetadataOwned(pod.Metadata.objectMetadata) && pod.Metadata.Labels[taskIDLabel] == resource.Metadata.Labels[taskIDLabel] && pod.Metadata.Annotations[kubeworkload.SpecDigestKey] == binding.SpecDigest
}
