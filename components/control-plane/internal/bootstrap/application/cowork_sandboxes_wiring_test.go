package application

import (
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	appcowork "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/cowork"
)

// 编排 Run 统一使用 Managed E2B，Workers 绑定 managedworker.Worker。
func TestConfigureCoworkSandboxesWiresManagedE2B(t *testing.T) {
	in := newBuildExecutionInputs(t)
	module := buildTestExecution(t, in)
	service := &agentsservice.Service{}
	if err := appcowork.ConfigureSandboxes(service, module.managedE2B.worker); err != nil {
		t.Fatal(err)
	}
	if service.Workers != module.managedE2B.worker {
		t.Fatalf("service = %#v", service)
	}
	if err := appcowork.ConfigureSandboxes(service, nil); err == nil {
		t.Fatal("expected error when managedE2B is missing")
	}
}
