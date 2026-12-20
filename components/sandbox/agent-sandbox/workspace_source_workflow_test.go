package agentsandbox

import (
	"encoding/json"
	"strings"
	"testing"

	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func workflowSourceSpec() sandbox.SandboxSpec {
	spec := sourceTestSpec(sourceWorkspaceInput())
	spec.PersistentWorkspace, spec.Purpose, spec.WorkspaceID = nil, sandbox.PurposeTask, "ws-a"
	spec.TaskID, spec.SandboxID, spec.OwnerID = "task-a", "task-a", ""
	spec.Bootstrap.Runtime.Command = nil
	spec.Bootstrap.Repository = sandbox.RepositoryPlan{URL: "https://github.com/example/repo.git", BaseBranch: "main", BaseRevision: strings.Repeat("a", 40)}
	return spec
}

func newWorkflowSource(t *testing.T) (*Adapter, *workspaceSourceAPI, sandbox.Handle, source.Record) {
	t.Helper()
	a, api := newWorkspaceSourceAPI(t)
	handle, err := a.Create(t.Context(), workflowSourceSpec())
	if err != nil {
		t.Fatal(err)
	}
	resource := sourceReadResource(t, a, handle)
	record, err := decodeSourceRecord(resource.Metadata)
	if err != nil {
		t.Fatal(err)
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	object := api.objects[a.sandboxResourcePath(handle.Properties["sandbox"])]["spec"].(map[string]any)["podTemplate"].(map[string]any)
	pod := sourceCloneMap(t, object)
	metadata := pod["metadata"].(map[string]any)
	metadata["name"], metadata["uid"] = "workflow-pod", "workflow-pod-uid"
	metadata["ownerReferences"] = []any{map[string]any{"uid": record.Binding.SandboxUID, "controller": true}}
	pod["spec"].(map[string]any)["nodeName"] = "node-a"
	pod["status"] = map[string]any{"initContainerStatuses": []any{map[string]any{"name": source.InitContainerName, "restartCount": 0, "state": map[string]any{"running": map[string]any{"startedAt": "now"}}}}}
	api.objects[a.coreResourcePath("pods", "workflow-pod")] = pod
	return a, api, handle, record
}

func TestWorkflowSourceFreshPodPublishesBoundProofAndRetryReusesNonce(t *testing.T) {
	a, api, handle, initial := newWorkflowSource(t)
	if err := a.reconcileWorkspaceSource(t.Context(), handle, sourceReadResource(t, a, handle)); err != nil {
		t.Fatal(err)
	}
	result := readWorkflowResult(t, a, api, initial.Binding.Nonce)
	if result.Status != "ready" || result.Binding.SourceKind != source.EphemeralWorkflow || result.Binding.PodUID != "workflow-pod-uid" || result.Binding.ConsumerGeneration != 1 || result.Volume != nil || result.Binding.PVCUID != "" {
		t.Fatalf("result=%+v", result)
	}
	retry, err := a.Create(t.Context(), workflowSourceSpec())
	if err != nil {
		t.Fatal(err)
	}
	record, err := decodeSourceRecord(sourceReadResource(t, a, retry).Metadata)
	if err != nil || record.Binding.Nonce != initial.Binding.Nonce {
		t.Fatalf("retry=%+v %v", record, err)
	}
	// Runner已启动后，只能重发同一不可变结果；不能签新Pod。
	api.mu.Lock()
	pod := api.objects[a.coreResourcePath("pods", "workflow-pod")]
	pod["status"] = map[string]any{"containerStatuses": []any{map[string]any{"name": "runner", "state": map[string]any{"running": map[string]any{"startedAt": "now"}}}}}
	api.mu.Unlock()
	if err := a.reconcileWorkspaceSource(t.Context(), handle, sourceReadResource(t, a, handle)); err != nil {
		t.Fatal(err)
	}
	api.mu.Lock()
	pod["metadata"].(map[string]any)["uid"] = "replacement"
	api.mu.Unlock()
	if err := a.reconcileWorkspaceSource(t.Context(), handle, sourceReadResource(t, a, handle)); err == nil {
		t.Fatal("replacement Pod gained proof")
	}
}

func readWorkflowResult(t *testing.T, a *Adapter, api *workspaceSourceAPI, nonce string) source.Result {
	t.Helper()
	api.mu.Lock()
	defer api.mu.Unlock()
	object := api.objects[a.coreResourcePath("configmaps", source.ConfigMapPrefix+nonce[:40])]
	if object == nil {
		t.Fatal("source result missing")
	}
	raw := object["data"].(map[string]any)[source.ProviderDataKey].(string)
	var result source.Result
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestWorkflowSourceOldOrUnreviewedRuntimeDoesNotGainProof(t *testing.T) {
	for _, mode := range []string{"unknown image", "old Sandbox", "custom args"} {
		t.Run(mode, func(t *testing.T) {
			a, api := newWorkspaceSourceAPI(t)
			spec := workflowSourceSpec()
			if mode == "unknown image" {
				spec.Bootstrap.Runtime.Image = "runner@sha256:" + strings.Repeat("b", 64)
			}
			if mode == "custom args" {
				spec.Bootstrap.Runtime.Args = []string{"--runtime-dir=/other"}
			}
			if mode == "old Sandbox" {
				a.workspaceSourceRunnerImages = nil
			}
			handle, err := a.Create(t.Context(), spec)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "old Sandbox" {
				a.workspaceSourceRunnerImages = []string{"registry.example/runner@sha256:" + strings.Repeat("a", 64)}
				if _, err = a.Create(t.Context(), spec); err != nil {
					t.Fatal(err)
				}
			}
			resource := sourceReadResource(t, a, handle)
			if resource.Metadata.Annotations[source.AnnotationKey] != "" {
				t.Fatal("unexpected source proof")
			}
			api.mu.Lock()
			defer api.mu.Unlock()
			for key := range api.objects {
				if strings.Contains(key, "configmaps/"+source.ConfigMapPrefix) {
					t.Fatal("unexpected result")
				}
			}
		})
	}
}

func TestWorkflowSourceNewSandboxPinsCurrentRuntimeGeneration(t *testing.T) {
	a, _ := newWorkspaceSourceAPI(t)
	spec := workflowSourceSpec()
	spec.Bootstrap.Runtime.Env = []sandbox.EnvVar{{Name: "FUSION_TASK_RUNTIME_GENERATION", Value: "4"}}
	handle, err := a.Create(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	record, err := decodeSourceRecord(sourceReadResource(t, a, handle).Metadata)
	if err != nil || record.Binding.ConsumerGeneration != 4 {
		t.Fatalf("record=%+v err=%v", record, err)
	}
	spec.Bootstrap.Runtime.Env[0].Value = "5"
	if _, err = a.Create(t.Context(), spec); err == nil {
		t.Fatal("same Sandbox accepted new runtime generation")
	}
}
