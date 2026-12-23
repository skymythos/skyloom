package kubeworkload

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestPodTemplateUsesCurrentRunnerDefaultsAndWritableSessionSockets(t *testing.T) {
	template := PodTemplate(map[string]string{}, Task{}, "runner:test", "", 8081, 8082, "task-secret")
	spec := template["spec"].(map[string]any)
	container := spec["containers"].([]any)[0].(map[string]any)
	if _, exists := container["args"]; exists {
		t.Fatalf("default runner must not receive legacy args: %#v", container["args"])
	}
	mounts := map[string]string{}
	var homeMount map[string]any
	for _, raw := range container["volumeMounts"].([]any) {
		mount := raw.(map[string]any)
		mounts[mount["name"].(string)] = mount["mountPath"].(string)
		if mount["name"] == "home" {
			homeMount = mount
		}
	}
	if mounts["agent-session"] != "/var/run/fusion-agent" || mounts["agent-owner"] != "/var/run/fusion-owner" {
		t.Fatalf("runner session mounts = %#v", mounts)
	}
	if _, exists := homeMount["subPath"]; exists {
		t.Fatalf("ordinary Task home mount must keep the full volume: %#v", homeMount)
	}
	if initContainers := spec["initContainers"].([]any); len(initContainers) != 0 {
		t.Fatalf("ordinary Task init containers = %#v", initContainers)
	}
}

func TestPodTemplateMountsDevelopmentWorkspacePVCWithSubPaths(t *testing.T) {
	template := PodTemplate(map[string]string{}, Task{Purpose: sandbox.PurposeDevelopment, PersistentWorkspace: &sandbox.PersistentWorkspace{Reference: "dev-user-a"}}, "runner:test", "", 8081, 8082, "task-secret")
	spec := template["spec"].(map[string]any)
	volumes := namedVolumes(spec["volumes"].([]any))
	for _, name := range []string{"workspace"} {
		volume := volumes[name]
		claim, ok := volume["persistentVolumeClaim"].(map[string]any)
		if !ok || claim["claimName"] != "dev-user-a" {
			t.Fatalf("%s volume = %#v", name, volume)
		}
	}
	for _, name := range []string{"runtime", "tmp", "agent-session", "agent-owner"} {
		if _, ok := volumes[name]["emptyDir"]; !ok {
			t.Fatalf("%s must remain ephemeral: %#v", name, volumes[name])
		}
	}
	mounts := map[string]map[string]any{}
	for _, raw := range spec["containers"].([]any)[0].(map[string]any)["volumeMounts"].([]any) {
		mount := raw.(map[string]any)
		mounts[mount["mountPath"].(string)] = mount
	}
	if mounts["/workspace"]["mountPath"] != "/workspace" || mounts["/workspace"]["subPath"] != "workspace" {
		t.Fatalf("workspace mount = %#v", mounts["/workspace"])
	}
	if mounts["/home/fusion"]["mountPath"] != "/home/fusion" || mounts["/home/fusion"]["subPath"] != "fusion" {
		t.Fatalf("home mount = %#v", mounts["/home/fusion"])
	}
	initContainers := spec["initContainers"].([]any)
	if len(initContainers) != 1 {
		t.Fatalf("init containers = %#v", initContainers)
	}
	init := initContainers[0].(map[string]any)
	if init["name"] != "development-home-init" || !strings.Contains(init["command"].([]string)[2], "/workspace-volume/workspace") {
		t.Fatalf("persistent workspace init = %#v", init)
	}
}

func TestPodTemplateKeepsEphemeralWorkspaceWhenPersistentWorkspaceIsUnset(t *testing.T) {
	template := PodTemplate(map[string]string{}, Task{Purpose: sandbox.PurposeDevelopment}, "runner:test", "", 8081, 8082, "task-secret")
	volumes := namedVolumes(template["spec"].(map[string]any)["volumes"].([]any))
	for _, name := range []string{"workspace", "home", "runtime", "tmp", "agent-session", "agent-owner"} {
		if _, ok := volumes[name]["emptyDir"]; !ok {
			t.Fatalf("%s must remain the legacy emptyDir volume: %#v", name, volumes[name])
		}
	}
	mounts := namedMounts(template["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)["volumeMounts"].([]any))
	if _, exists := mounts["workspace"]["subPath"]; exists {
		t.Fatalf("legacy workspace mount must not set a subPath: %#v", mounts["workspace"])
	}
}

func namedVolumes(raw []any) map[string]map[string]any {
	volumes := make(map[string]map[string]any, len(raw))
	for _, value := range raw {
		volume := value.(map[string]any)
		volumes[volume["name"].(string)] = volume
	}
	return volumes
}

func namedMounts(raw []any) map[string]map[string]any {
	mounts := make(map[string]map[string]any, len(raw))
	for _, value := range raw {
		mount := value.(map[string]any)
		mounts[mount["name"].(string)] = mount
	}
	return mounts
}

func TestRepositoryCloneUsesSupervisedPreparation(t *testing.T) {
	container := repositoryCloneContainer("runner:test", Task{Env: []EnvVar{{Name: "FUSION_GIT_CLONE_TIMEOUT", Value: "30m"}, {Name: "FUSION_GIT_CLONE_IDLE_TIMEOUT", Value: "4m"}, {Name: "UNRELATED", Value: "private"}}}, "task-secret")
	command := container["command"].([]string)
	if len(command) != 3 {
		t.Fatalf("repository clone command = %#v", command)
	}
	for _, required := range []string{"/app/fusion-harness repository-prepare", `--branch="$FUSION_GIT_BASE_BRANCH"`, `--revision="$FUSION_GIT_BASE_REVISION"`, "GIT_ASKPASS=/tmp/fusion-askpass"} {
		if !strings.Contains(command[2], required) {
			t.Fatalf("repository clone command does not contain %q: %s", required, command[2])
		}
	}
	values := map[string]string{}
	for _, raw := range container["env"].([]any) {
		env := raw.(map[string]any)
		values[env["name"].(string)], _ = env["value"].(string)
	}
	if values["FUSION_GIT_CLONE_TIMEOUT"] != "30m" || values["FUSION_GIT_CLONE_IDLE_TIMEOUT"] != "" || values["UNRELATED"] != "" {
		t.Fatalf("clone budget environment = %#v", values)
	}
}

func TestNetworkPolicyRestrictedEgressAllowsProjectMemoryPortOnControlPlane(t *testing.T) {
	policy := NetworkPolicyObject("sandbox-netpol", map[string]string{taskIDLabel: "dev-1", installationIDLabel: "fusion"}, sandbox.NetworkIntent{EgressPolicy: sandbox.EgressDenyAll})
	egress := policy["spec"].(map[string]any)["egress"].([]any)
	controlPlaneRule := egress[1].(map[string]any)
	ports := map[int]bool{}
	for _, raw := range controlPlaneRule["ports"].([]any) {
		item := raw.(map[string]any)
		if item["protocol"] == "TCP" {
			ports[item["port"].(int)] = true
		}
	}
	for _, want := range []int{8080, 8082, 8085} {
		if !ports[want] {
			t.Fatalf("restricted egress missing control-plane TCP port %d: %#v", want, controlPlaneRule)
		}
	}
}

func TestPodTemplateRendersStartupProbeForDevelopmentAndGroup(t *testing.T) {
	for _, purpose := range []sandbox.Purpose{sandbox.PurposeDevelopment, sandbox.PurposeGroup} {
		template := PodTemplate(nil, Task{
			Purpose:   purpose,
			Readiness: sandbox.Readiness{HTTPPath: "/healthz", Port: 8081, Timeout: 45 * time.Second},
		}, "runner:test", "", 8081, 8082, "secret")
		runner := template["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
		probe, ok := runner["startupProbe"].(map[string]any)
		if !ok {
			t.Fatalf("%s missing startupProbe on runner", purpose)
		}
		if probe["periodSeconds"] != 1 || probe["initialDelaySeconds"] != 0 || probe["failureThreshold"] != 45 {
			t.Fatalf("%s startupProbe = %#v", purpose, probe)
		}
		httpGet := probe["httpGet"].(map[string]any)
		if httpGet["path"] != "/healthz" || httpGet["port"] != 8081 {
			t.Fatalf("%s startupProbe httpGet = %#v", purpose, httpGet)
		}
	}

	taskTemplate := PodTemplate(nil, Task{Purpose: sandbox.PurposeTask}, "runner:test", "", 8081, 8082, "secret")
	taskRunner := taskTemplate["spec"].(map[string]any)["containers"].([]any)[0].(map[string]any)
	if _, exists := taskRunner["startupProbe"]; exists {
		t.Fatalf("ordinary task should not add development/group startupProbe: %#v", taskRunner["startupProbe"])
	}
}

func TestPodTemplateRendersStickyPreferredNodeAffinity(t *testing.T) {
	withoutNode := PodTemplate(nil, Task{Purpose: sandbox.PurposeDevelopment}, "runner:test", "", 8081, 8082, "secret")
	if _, exists := withoutNode["spec"].(map[string]any)["affinity"]; exists {
		t.Fatalf("empty PreferredNodeName must not emit affinity: %#v", withoutNode["spec"])
	}

	withNode := PodTemplate(nil, Task{Purpose: sandbox.PurposeDevelopment, PreferredNodeName: "worker-node-7"}, "runner:test", "", 8081, 8082, "secret")
	affinity, ok := withNode["spec"].(map[string]any)["affinity"].(map[string]any)
	if !ok {
		t.Fatalf("missing affinity when PreferredNodeName is set: %#v", withNode["spec"])
	}
	want := map[string]any{
		"nodeAffinity": map[string]any{
			"preferredDuringSchedulingIgnoredDuringExecution": []any{
				map[string]any{
					"weight": 100,
					"preference": map[string]any{
						"matchExpressions": []any{
							map[string]any{
								"key":      "kubernetes.io/hostname",
								"operator": "In",
								"values":   []string{"worker-node-7"},
							},
						},
					},
				},
			},
		},
	}
	if !reflect.DeepEqual(affinity, want) {
		t.Fatalf("affinity = %#v, want %#v", affinity, want)
	}
}
