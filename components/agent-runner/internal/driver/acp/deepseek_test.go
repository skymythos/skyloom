package acpdriver

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/dshconfig"
)

func TestDeepSeekEnvironmentRejectsAmbientHomesAndPinsManagedHome(t *testing.T) {
	resolved := model.Resolved{ModelID: "model", BaseURL: "https://gateway.example/v1", Protocol: "openai-chat-completions", RuntimeCapabilities: modelv1.RuntimeCapabilities{ContextWindowTokens: 128000, MaxOutputTokens: 4096}}
	for _, values := range [][]string{nil, {"HOME=relative"}} {
		if _, err := harness.PrepareDeepSeekEnvironment(values, resolved.Native()); err == nil {
			t.Fatal("ambient/relative home accepted")
		}
	}
	home := t.TempDir()
	env, err := harness.PrepareDeepSeekEnvironment([]string{"HOME=" + home, "DSH_HOME=/ambient"}, resolved.Native())
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(env, "DSH_HOME=/ambient") || !slices.Contains(env, "DSH_HOME="+filepath.Join(home, ".dsh")) {
		t.Fatalf("environment=%v", env)
	}
	if _, err := os.Stat(filepath.Join(home, ".dsh", dshconfig.PatchFile)); err != nil {
		t.Fatal(err)
	}
	resolved.Source = "local_cli"
	if _, err := harness.PrepareDeepSeekEnvironment([]string{"HOME=" + home}, resolved.Native()); err == nil {
		t.Fatal("unimplemented local CLI accepted")
	}
}
