package kubeworkload

import (
	"reflect"
	"strings"
	"testing"
	"time"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestGroupTopologyUsesNativeRunnerAndDurableHomeWithoutPersonalIdentity(t *testing.T) {
	spec := sandbox.SandboxSpec{Purpose: sandbox.PurposeGroup, InstallationID: "fusion-local", SandboxID: "group-env-a", TaskID: "group-env-a", OwnerID: "group-a", RuntimeRevision: 1, TemplateRef: "group-native", RequiredFeatures: []sandbox.Feature{sandbox.FeatureLifecycle, sandbox.FeatureBootstrap},
		PersistentWorkspace: &sandbox.PersistentWorkspace{Reference: "group-pvc-a", Identity: "pvc-uid", BootstrapOwnerID: "group-a", BootstrapEnvironmentID: "group-env-a", BootstrapNonce: strings.Repeat("a", 64)},
		Bootstrap:           sandbox.BootstrapPlan{Runtime: sandbox.RuntimePlan{Image: "registry.example/runner@sha256:" + strings.Repeat("b", 64), Command: []string{"/app/fusion-harness", "sandbox"}, Env: []sandbox.EnvVar{{Name: "FUSION_GROUP_SANDBOX_ID", Value: "group-a"}}}, Network: sandbox.NetworkIntent{EgressPolicy: sandbox.EgressAllowAll}, Readiness: sandbox.Readiness{HTTPPath: "/healthz", Port: 8081, Timeout: time.Minute}, AccessPorts: []sandbox.AccessPort{{Name: "workspace-api", Port: 8081, Exposure: sandbox.AccessInternal}}}}
	task, err := TranslateTopology(spec)
	if err != nil {
		t.Fatal(err)
	}
	if task.InitializeRepository || task.Labels["fusion.io/user-id"] != "" || task.Labels["fusion.io/group-id"] != "group-a" || task.Labels[PurposeLabel] != "group" {
		t.Fatalf("group topology: %+v", task)
	}
	pod := PodTemplate(task.Labels, task, spec.Bootstrap.Runtime.Image, "runner", 8081, 8082, "secret")["spec"].(map[string]any)
	runner := pod["containers"].([]any)[0].(map[string]any)
	if !reflect.DeepEqual(runner["command"], []string{"/app/fusion-harness", "sandbox"}) {
		t.Fatal(runner["command"])
	}
	if len(runner["ports"].([]any)) != 1 || pod["enableServiceLinks"] != false {
		t.Fatal("duplicate ports or service environment injection")
	}
	if len(pod["initContainers"].([]any)) != 1 {
		t.Fatal("group home initialization missing or repository clone enabled")
	}
	mounts := map[string]map[string]any{}
	for _, raw := range runner["volumeMounts"].([]any) {
		m := raw.(map[string]any)
		mounts[m["mountPath"].(string)] = m
	}
	for path, sub := range map[string]string{"/workspace": "workspace", "/home/fusion": "fusion"} {
		if mounts[path]["name"] != "workspace" || mounts[path]["subPath"] != sub {
			t.Fatalf("unsafe group volume projection %s: %+v", path, mounts[path])
		}
	}
}
