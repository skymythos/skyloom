package agentsandbox

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/sandbox/agent-sandbox/internal/kubeworkload"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestDevelopmentSandboxKubernetesAdmission(t *testing.T) {
	kubeContext := os.Getenv("FUSION_TEST_KUBE_CONTEXT")
	if kubeContext == "" {
		t.Skip("FUSION_TEST_KUBE_CONTEXT is required for server-side admission validation")
	}
	adapter, err := New(Config{APIURL: "https://kubernetes.example", Namespace: "default", InstallationID: "fusion-test", DefaultImage: "registry.example/development@sha256:" + strings.Repeat("a", 64), RuntimeClassName: "default"})
	if err != nil {
		t.Fatal(err)
	}
	task := kubeworkload.Task{ID: "dev-admission-test", Purpose: sandbox.PurposeDevelopment, PersistentWorkspace: &sandbox.PersistentWorkspace{Reference: "dev-admission-test"}, RuntimeCommand: []string{"/app/fusion-harness", "sandbox"}, AccessPorts: []sandbox.AccessPort{
		{Name: "workspace-api", Port: 8081, Exposure: sandbox.AccessInternal},
		{Name: "terminal", Port: 17681, Exposure: sandbox.AccessInternal},
	}}
	object := adapter.sandboxObject("dev-admission-test", map[string]string{"fusion.io/task-id": task.ID}, task)
	data, err := json.Marshal(object)
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), "kubectl", "--context", kubeContext, "-n", "default", "create", "--dry-run=server", "-f", "-", "-o", "json")
	command.Stdin = bytes.NewReader(data)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("development Sandbox admission failed: %v\n%s", err, output)
	}
	var admitted struct {
		Spec struct {
			PodTemplate struct {
				Spec struct {
					EnableServiceLinks *bool `json:"enableServiceLinks"`
				} `json:"spec"`
			} `json:"podTemplate"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(output, &admitted); err != nil {
		t.Fatalf("decode admitted Sandbox: %v", err)
	}
	flag := admitted.Spec.PodTemplate.Spec.EnableServiceLinks
	if flag == nil || *flag {
		t.Fatal("集群准入后必须保留 enableServiceLinks=false，不能被 CRD 裁剪或默认值覆盖")
	}
}
