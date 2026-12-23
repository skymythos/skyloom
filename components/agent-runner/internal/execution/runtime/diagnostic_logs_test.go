package taskruntime

import (
	"strings"
	"testing"

	nativecore "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	acpdriver "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/driver/acp"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
)

func TestTaskRuntimeSanitizesDiagnosticLogsWithFrozenModel(t *testing.T) {
	driver, err := acpdriver.New(acpdriver.Config{Adapters: nativecore.Adapters(map[string][]string{"codex": agentruntime.CommandOverride("codex", "codex-acp"), "claude": agentruntime.CommandOverride("claude", "claude-acp"), "pi": agentruntime.CommandOverride("pi", ""), "deepseek": agentruntime.CommandOverride("deepseek", "")}), Model: model.Resolved{Secret: "bare-model-secret"}})
	if err != nil {
		t.Fatal(err)
	}
	runtime := &ACPRuntime{driver: driver}
	if result := runtime.SanitizeDiagnosticLog("startup failed: bare-model-secret"); strings.Contains(result, "bare-model-secret") || !strings.Contains(result, "startup failed") {
		t.Fatalf("diagnostic = %q", result)
	}
}
