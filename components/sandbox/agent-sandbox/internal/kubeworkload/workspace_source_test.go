package kubeworkload

import (
	"encoding/json"
	"strings"
	"testing"

	source "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/source/v1"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestWorkspaceSourceTemplateHasIndependentReadonlyProof(t *testing.T) {
	task := Task{Purpose: sandbox.PurposeDevelopment, RuntimeCommand: []string{"/app/fusion-harness", "sandbox"}, PersistentWorkspace: &sandbox.PersistentWorkspace{Reference: "claim"}, WorkspaceSource: &source.Binding{Nonce: strings.Repeat("a", 64)}}
	template := PodTemplate(nil, task, "image", "", 8081, 8082, "secret")
	spec := template["spec"].(map[string]any)
	init := spec["initContainers"].([]any)
	if len(init) != 2 || init[0].(map[string]any)["name"] != source.InitContainerName || init[1].(map[string]any)["name"] != "development-home-init" {
		t.Fatal(init)
	}
	runner := spec["containers"].([]any)[0].(map[string]any)
	mounts := runner["volumeMounts"].([]any)
	for _, value := range mounts {
		mount := value.(map[string]any)
		if mount["mountPath"] == source.InitVolumeRoot {
			t.Fatal("runner exposes PVC root")
		}
		if mount["name"] == source.MarkerVolumeName && mount["readOnly"] != true {
			t.Fatal("writable marker")
		}
	}
	encoded, _ := json.Marshal(runner["env"])
	if !strings.Contains(string(encoded), `"fieldPath":"metadata.uid"`) {
		t.Fatal(string(encoded))
	}
	if spec["automountServiceAccountToken"] != false {
		t.Fatal("service token enabled")
	}
	task.WorkspaceSource = nil
	legacy := PodTemplate(nil, task, "old-image", "", 8081, 8082, "secret")["spec"].(map[string]any)
	if len(legacy["initContainers"].([]any)) != 1 {
		t.Fatal("legacy image waits for source")
	}
}

func TestWorkspaceSourceRejectsReservedRuntimeAndLeaseEnvironment(t *testing.T) {
	for _, name := range []string{source.PodUIDEnv, source.NonceEnv, "FUSION_WORKSPACE_SOURCE_SUPPORTS"} {
		spec := sandbox.SandboxSpec{Bootstrap: sandbox.BootstrapPlan{Runtime: sandbox.RuntimePlan{Env: []sandbox.EnvVar{{Name: name, Value: "forged"}}}}}
		if validateSourceEnvironment(spec) == nil {
			t.Fatal("reserved env accepted", name)
		}
		spec.Bootstrap.Runtime.Env = nil
		spec.Bootstrap.SecretLeases = []sandbox.SecretLeaseRef{{LeaseID: "lease", Audience: "runner:dev", Bindings: []string{name}}}
		if validateSourceEnvironment(spec) == nil {
			t.Fatal("reserved secret binding accepted", name)
		}
	}
	if err := validateSourceEnvironment(sandbox.SandboxSpec{}); err != nil {
		t.Fatal(err)
	}
}
