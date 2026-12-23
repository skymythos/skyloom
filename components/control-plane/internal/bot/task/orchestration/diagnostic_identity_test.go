package remotetask

import (
	"encoding/hex"
	"strings"
	"testing"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	diagnostics "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnostics"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
)

func TestTaskDiagnosticBootstrapBindsRuntimeGenerationAndKeepsKeyInRunnerLease(t *testing.T) {
	authority, err := diagnostics.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	manager := &Manager{diagnostics: authority, tokenKey: []byte(strings.Repeat("k", 32))}
	material, err := manager.runtimeBootstrap("workspace-a", "task-a", "sandbox-a", 3, "runner-token", llmgateway.ResolvedModel{}, gitconnector.ResolvedCredential{Anonymous: true}, KnowledgeResolution{}, CapabilityResolution{}, toolchain.Lock{}, "workflow", "flow-a", "run-a")
	if err != nil {
		t.Fatal(err)
	}
	_, key, err := authority.Provision(sandboxidentity.Identity{Kind: "task", ID: "task-a", Generation: 3})
	if err != nil {
		t.Fatal(err)
	}
	if string(material.runner[diagnostics.EnvBootstrapKey]) != hex.EncodeToString(key) {
		t.Fatal("wrong runtime bootstrap proof key")
	}
	for _, env := range material.environment {
		if env.Name == diagnostics.EnvBootstrapKey || strings.Contains(env.Value, "PRIVATE KEY") {
			t.Fatal("private diagnostic material leaked into immutable env")
		}
	}
	ports := diagnosticAccessPorts(true)
	if len(ports) != 1 || ports[0].Port != 17690 || len(diagnosticAccessPorts(false)) != 0 {
		t.Fatalf("ports=%+v", ports)
	}
	_, other, err := authority.Provision(sandboxidentity.Identity{Kind: "task", ID: "task-a", Generation: 4})
	if err != nil {
		t.Fatal(err)
	}
	if hex.EncodeToString(other) == string(material.runner[diagnostics.EnvBootstrapKey]) {
		t.Fatal("rebuilt runtime reused bootstrap identity key")
	}
}
