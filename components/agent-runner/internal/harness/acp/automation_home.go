package acpharness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/piconfig"
)

const bundledCodexCatalogPath = "/etc/fusion/codex-models.json"

func loadOptionalCodexCatalog(path string) CodexModelCatalog {
	catalog, err := LoadCodexModelCatalog(path)
	if err != nil {
		return CodexModelCatalog{Models: []json.RawMessage{}}
	}
	return catalog
}

// PrepareAutomationModel 写入当前 attempt 的可写目录，不修改只读模板。
func PrepareAutomationModel(runtimeID, work string, resolved harness.Model) error {
	if runtimeID == "codex" {
		if err := os.MkdirAll(filepath.Join(work, ".codex"), 0o700); err != nil {
			return err
		}
		return loadOptionalCodexCatalog(bundledCodexCatalogPath).Prepare(work, "codex", resolved, "")
	}
	if runtimeID != "pi" {
		return nil
	}
	agentDir := filepath.Join(work, ".pi", "agent")
	if err := os.MkdirAll(agentDir, 0o700); err != nil {
		return err
	}
	route := piconfig.Route{ProviderID: piconfig.ProviderID, ModelID: resolved.ModelID}
	files, err := piconfig.Build(piconfig.Request{Models: []piconfig.Model{{Route: route, BaseURL: resolved.BaseURL, Protocol: resolved.Protocol, APIKeyEnvironment: runnerv1.RunnerModelAPIKeyEnv, ContextWindowTokens: resolved.ContextWindowTokens, MaxOutputTokens: resolved.MaxOutputTokens, Inputs: slices.Clone(resolved.InputModalities)}}, Primary: route})
	if err != nil {
		return err
	}
	for _, file := range files {
		if err := os.WriteFile(filepath.Join(agentDir, file.Path), file.Content, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// AutomationHomeEnvironment 返回原生 CLI 要求的受管扩展和 HOME，其他执行方式不注入。
func AutomationHomeEnvironment(runtimeID, work string) []string {
	switch runtimeID {
	case "codex":
		return []string{"HOME=" + work, "CODEX_HOME=" + filepath.Join(work, ".codex")}
	case "pi":
		return []string{"HOME=" + work, "PI_CODING_AGENT_DIR=" + filepath.Join(work, ".pi", "agent")}
	default:
		return nil
	}
}
