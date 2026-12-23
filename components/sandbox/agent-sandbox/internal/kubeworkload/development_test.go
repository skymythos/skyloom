package kubeworkload

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestTranslateDevelopmentSandboxSkipsRepositoryCloneAndExposesPorts(t *testing.T) {
	spec := sandbox.SandboxSpec{Purpose: sandbox.PurposeDevelopment, InstallationID: "fusion-local", SandboxID: "dev-a", TaskID: "dev-a", OwnerID: "user-a", RuntimeRevision: 1, TemplateRef: "dev-workbench@1", PersistentWorkspace: &sandbox.PersistentWorkspace{Reference: "dev-user-a", BootstrapOwnerID: "owner-a", BootstrapEnvironmentID: "env-a", BootstrapNonce: "nonce-a"}, Resources: sandbox.ResourceRequirements{Requests: map[string]string{"cpu": "2"}}, Bootstrap: sandbox.BootstrapPlan{Runtime: sandbox.RuntimePlan{Image: "registry.example/fusion@sha256:" + strings.Repeat("a", 64), Command: []string{"/app/fusion-harness", "sandbox"}}, Network: sandbox.NetworkIntent{EgressPolicy: sandbox.EgressAllowList, AllowedHosts: []string{"control-plane.fusion.svc:8082"}}, Readiness: sandbox.Readiness{HTTPPath: "/healthz", Port: 8081, Timeout: time.Minute}, AccessPorts: []sandbox.AccessPort{{Name: "workspace-api", Port: 8081, Exposure: sandbox.AccessInternal}, {Name: "terminal", Port: 17681, Exposure: sandbox.AccessInternal}}}, RequiredFeatures: []sandbox.Feature{sandbox.FeatureLifecycle, sandbox.FeatureBootstrap}}
	task, err := TranslateTopology(spec)
	if err != nil {
		t.Fatal(err)
	}
	if task.Purpose != sandbox.PurposeDevelopment || task.InitializeRepository || len(task.AccessPorts) != 2 || task.AccessPorts[0].Name != "workspace-api" || task.AccessPorts[0].Port != 8081 {
		t.Fatalf("task = %#v", task)
	}
	if task.Labels["fusion.io/user-id"] != "user-a" || task.Labels["fusion.io/workspace-id"] != "" {
		t.Fatalf("development identity labels = %#v", task.Labels)
	}
	if task.PersistentWorkspace == nil || task.PersistentWorkspace.Reference != "dev-user-a" || task.PersistentWorkspace.BootstrapOwnerID != "owner-a" || task.PersistentWorkspace.BootstrapEnvironmentID != "env-a" || task.PersistentWorkspace.BootstrapNonce != "nonce-a" {
		t.Fatalf("persistent workspace = %#v", task.PersistentWorkspace)
	}
	if task.PersistentWorkspace == spec.PersistentWorkspace {
		t.Fatal("translated topology aliases the source persistent-workspace DTO")
	}
	template := PodTemplate(TaskLabels(nil, "dev-a", "fusion-local"), task, spec.Bootstrap.Runtime.Image, "fusion-runner", 8081, 8082, "dev-a")
	podSpec := template["spec"].(map[string]any)
	initContainers := podSpec["initContainers"].([]any)
	if len(initContainers) != 1 {
		t.Fatalf("init containers = %#v", initContainers)
	}
	homeInit := initContainers[0].(map[string]any)
	if homeInit["name"] != "development-home-init" || homeInit["image"] != spec.Bootstrap.Runtime.Image || !reflect.DeepEqual(homeInit["command"], []string{"sh", "-ec", "umask 077\nmkdir -p /home-volume/fusion /workspace-volume/workspace\nchmod 0700 /home-volume/fusion /workspace-volume/workspace"}) {
		t.Fatalf("home init = %#v", homeInit)
	}
	if !reflect.DeepEqual(homeInit["volumeMounts"], []any{map[string]any{"name": "workspace", "mountPath": "/home-volume"}, map[string]any{"name": "workspace", "mountPath": "/workspace-volume"}}) || !reflect.DeepEqual(homeInit["securityContext"], containerSecurityObject()) {
		t.Fatalf("home init security = %#v", homeInit)
	}
	runner := podSpec["containers"].([]any)[0].(map[string]any)
	for _, value := range runner["volumeMounts"].([]any) {
		mount := value.(map[string]any)
		if mount["mountPath"] == "/workspace" && (mount["name"] != "workspace" || mount["subPath"] != "workspace") {
			t.Fatalf("workspace mount = %#v", mount)
		}
		if mount["mountPath"] == "/home/fusion" {
			if mount["name"] != "workspace" || mount["subPath"] != "fusion" {
				t.Fatalf("home mount = %#v", mount)
			}
			return
		}
	}
	t.Fatal("runner home mount is missing")
}

func TestDevelopmentPodTemplateDeclaresOnlyManagedServicePorts(t *testing.T) {
	task := Task{Purpose: sandbox.PurposeDevelopment, AccessPorts: []sandbox.AccessPort{
		{Name: "workspace-api", Port: 8081, Exposure: sandbox.AccessInternal},
		{Name: "terminal", Port: 17681, Exposure: sandbox.AccessInternal},
	}}
	template := PodTemplate(nil, task, "test-image", "fusion-runner", 8081, 8082, "test-secret")
	runner := template["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
	want := []any{
		map[string]any{"name": "workspace-api", "containerPort": int32(8081)},
		map[string]any{"name": "terminal", "containerPort": int32(17681)},
	}
	if !reflect.DeepEqual(runner["ports"], want) {
		t.Fatalf("development ports = %#v, want only managed services %#v; duplicate containerPort/protocol entries are rejected by Kubernetes", runner["ports"], want)
	}
}

func TestDevelopmentPodTemplateDisablesServiceLinksAndPreservesExplicitEnvironment(t *testing.T) {
	task := Task{
		Purpose: sandbox.PurposeDevelopment,
		Env: []sandbox.EnvVar{
			{Name: "FUSION_WORKSPACE_API_PORT", Value: "8081"},
			{Name: "USER_SERVICE_URL", Value: "http://user-service:8080"},
		},
		SecretEnv: []SecretEnvVar{{Name: "USER_API_KEY", SecretKey: "user-key"}},
	}
	spec := PodTemplate(nil, task, "test-image", "fusion-runner", 8081, 8082, "test-secret")["spec"].(map[string]any)
	if spec["enableServiceLinks"] != false {
		t.Fatal("开发机必须关闭命名空间 Service 环境变量自动注入")
	}
	runner := spec["containers"].([]any)[0].(map[string]any)
	want := []any{
		map[string]any{"name": "FUSION_WORKSPACE_API_PORT", "value": "8081"},
		map[string]any{"name": "USER_SERVICE_URL", "value": "http://user-service:8080"},
		map[string]any{"name": "USER_API_KEY", "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": "test-secret", "key": "user-key"}}},
	}
	if !reflect.DeepEqual(runner["env"], want) {
		t.Fatalf("显式配置和 Secret 引用发生变化: %#v", runner["env"])
	}
	if _, exists := spec["dnsPolicy"]; exists {
		t.Fatal("关闭 Service ENV 不应覆盖集群默认 DNS 策略")
	}
	ordinary := PodTemplate(nil, Task{}, "test-image", "fusion-runner", 8081, 8082, "test-secret")["spec"].(map[string]any)
	if _, exists := ordinary["enableServiceLinks"]; exists {
		t.Fatal("开发机精简不应改变普通 Task 的 Service ENV 策略")
	}
}

func TestDevelopmentPVCUsesSingleVolumeForHomeAndWorkspace(t *testing.T) {
	spec := PodTemplate(nil, Task{Purpose: sandbox.PurposeDevelopment, PersistentWorkspace: &sandbox.PersistentWorkspace{Reference: "dev-pvc"}}, "runner:test", "", 8081, 8082, "secret")["spec"].(map[string]any)
	claims := 0
	for _, raw := range spec["volumes"].([]any) {
		if raw.(map[string]any)["persistentVolumeClaim"] != nil {
			claims++
		}
	}
	if claims != 1 {
		t.Fatalf("one PVC must have exactly one volume name; got %d", claims)
	}
	runner := spec["containers"].([]any)[0].(map[string]any)
	found := map[string]map[string]any{}
	for _, raw := range runner["volumeMounts"].([]any) {
		m := raw.(map[string]any)
		found[m["mountPath"].(string)] = m
	}
	for path, sub := range map[string]string{"/workspace": "workspace", "/home/fusion": "fusion"} {
		if found[path]["name"] != "workspace" || found[path]["subPath"] != sub {
			t.Fatalf("persistent path changed: %s %+v", path, found[path])
		}
	}
}
