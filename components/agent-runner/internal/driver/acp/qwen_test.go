package acpdriver

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/qwenconfig"
)

func TestQwenEnvironmentRejectsAmbientHomesAndPinsManagedHome(t *testing.T) {
	resolved := model.Resolved{ModelID: "qwen3-coder-plus", BaseURL: "https://gateway.example/v1", Protocol: "openai-chat-completions", RuntimeCapabilities: modelv1.RuntimeCapabilities{ContextWindowTokens: 131072, MaxOutputTokens: 8192}}
	for _, values := range [][]string{nil, {"HOME=relative"}} {
		if _, err := harness.PrepareQwenEnvironment(values, resolved.Native()); err == nil {
			t.Fatal("ambient/relative home accepted")
		}
	}
	home := t.TempDir()
	env, err := harness.PrepareQwenEnvironment([]string{"HOME=" + home, "QWEN_HOME=/ambient"}, resolved.Native())
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(env, "QWEN_HOME=/ambient") || !slices.Contains(env, "QWEN_HOME="+filepath.Join(home, ".qwen")) {
		t.Fatalf("environment=%v", env)
	}
	if _, err := os.Stat(filepath.Join(home, ".qwen", qwenconfig.SettingsFile)); err != nil {
		t.Fatal(err)
	}
	resolved.Source = "local_cli"
	if _, err := harness.PrepareQwenEnvironment([]string{"HOME=" + home}, resolved.Native()); err == nil {
		t.Fatal("unimplemented local CLI accepted")
	}
}
