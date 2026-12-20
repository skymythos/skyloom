package application

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxaccess "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/access"
)

type workerModuleSandboxRuntime struct{ sandboxaccess.RuntimeService }

// workerModuleDeps 返回不配置 Sandbox 访问的依赖；NewWorker 记录收到的配置。
func workerModuleDeps(captured *workspaceagent.WorkerConfig) workerDependencies {
	return workerDependencies{
		Worker: workspaceagent.WorkerConfig{WorkerID: "workspace-agent-cp-1"},
		NewWorker: func(config workspaceagent.WorkerConfig) (*workspaceagent.Worker, error) {
			*captured = config
			return &workspaceagent.Worker{}, nil
		},
		LocalConversations: &conversationworkspace.AgentConversationClient{},
	}
}

func clearWorkerModuleEnvironment(t *testing.T) {
	t.Helper()
	for _, name := range []string{"FUSION_SANDBOX_ACCESS_KEY", "FUSION_SANDBOX_GATEWAY_RESOLVER_TOKEN"} {
		t.Setenv(name, "")
	}
}

func TestBuildWorkerPassesTheConfigurationAndSkipsSandboxAccess(t *testing.T) {
	clearWorkerModuleEnvironment(t)
	var config workspaceagent.WorkerConfig
	module, err := buildWorker(workerModuleDeps(&config))
	if err != nil || module.Worker == nil || module.SandboxAccess != nil || config.WorkerID != "workspace-agent-cp-1" {
		t.Fatalf("module=%#v config=%#v err=%v", module, config, err)
	}
}

func TestBuildWorkerReportsWorkerOpenFailure(t *testing.T) {
	clearWorkerModuleEnvironment(t)
	var config workspaceagent.WorkerConfig
	deps := workerModuleDeps(&config)
	cause := errors.New("worker invalid")
	deps.NewWorker = func(workspaceagent.WorkerConfig) (*workspaceagent.Worker, error) { return nil, cause }
	_, err := buildWorker(deps)
	if failure := requireLarkStartupFailure(t, err, 2, "open Workspace Agent worker"); !errors.Is(failure, cause) {
		t.Fatalf("cause = %v, want %v", failure.err, cause)
	}
}

func TestBuildSandboxAccessFromEnvironment(t *testing.T) {
	clearWorkerModuleEnvironment(t)
	if service, err := buildSandboxAccess(nil, nil, ""); service != nil || err != nil {
		t.Fatalf("without configuration = (%v, %v), want (nil, nil)", service, err)
	}
	t.Setenv("FUSION_SANDBOX_GATEWAY_RESOLVER_TOKEN", "resolver-token")
	t.Setenv("FUSION_SANDBOX_ACCESS_KEY", "short")
	_, err := buildSandboxAccess(nil, nil, "")
	failure := requireLarkStartupFailure(t, err, 2, "configure Sandbox access key")
	if failure.err != nil || len(failure.attrs) != 2 || !strings.Contains(failure.attrs[1].(string), "base64url encoded 32 bytes") {
		t.Fatalf("failure = %#v, want the original error attribute only", failure)
	}

	t.Setenv("FUSION_SANDBOX_ACCESS_KEY", base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("k", 32))))
	_, err = buildSandboxAccess(nil, workerModuleSandboxRuntime{}, "not a URL")
	_ = requireLarkStartupFailure(t, err, 2, "configure Sandbox access service")

	service, err := buildSandboxAccess(&identity.Service{}, workerModuleSandboxRuntime{}, "https://sandbox.example.test")
	if err != nil || service == nil {
		t.Fatalf("buildSandboxAccess = (%v, %v), want a service", service, err)
	}
}
