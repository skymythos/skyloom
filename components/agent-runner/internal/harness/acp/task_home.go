package acpharness

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness"
	runnerv1semantic "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/piconfig"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/qwenconfig"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
)

const (
	codexGatewayProviderID       = "custom-gateway"
	legacyCodexGatewayProviderID = "fusion_gateway"
)

// PrepareTaskHome materializes the native CLI configuration consumed by
// both unattended ACP executions and the Sandbox IDE/terminal. Credentials stay
// in the task-scoped environment; the files only name the injected key variable.
func PrepareTaskHome(home string, resolved harness.Model, stageInstructions string) error {
	if !filepath.IsAbs(home) {
		return errors.New("native Agent home must be absolute")
	}
	protocol := runnerv1semantic.ModelProtocol(resolved.Protocol)
	if !protocol.Valid() {
		return fmt.Errorf("unsupported native Agent model protocol %q", resolved.Protocol)
	}
	if err := prepareTaskDirectories(home); err != nil {
		return err
	}
	if err := prepareTaskProtocol(home, resolved, stageInstructions, protocol); err != nil {
		return err
	}
	if err := preparePiTaskHome(home, resolved, stageInstructions); err != nil {
		return err
	}
	if err := prepareQwenTaskHome(home, resolved, stageInstructions); err != nil {
		return err
	}
	if info, err := os.Lstat(filepath.Join(home, ".dsh")); err != nil || !info.IsDir() {
		return errors.New("unsafe DeepSeek Harness configuration directory")
	}
	if err := replacePrivateFile(filepath.Join(home, ".dsh", "AGENTS.md"), []byte(stageInstructions)); err != nil {
		return fmt.Errorf("materialize DeepSeek Harness Stage instructions: %w", err)
	}
	return systemskills.PrepareHome(home)
}

func prepareTaskDirectories(home string) error {
	for _, directory := range []string{home, filepath.Join(home, ".claude"), filepath.Join(home, ".codex"), filepath.Join(home, ".pi", "agent"), filepath.Join(home, ".dsh"), filepath.Join(home, ".qwen"), filepath.Join(home, ".cache")} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			return fmt.Errorf("create native Agent configuration directory: %w", err)
		}
	}
	return nil
}

func prepareTaskProtocol(home string, resolved harness.Model, stageInstructions string, protocol runnerv1semantic.ModelProtocol) error {
	switch protocol {
	case runnerv1semantic.ModelProtocolAnthropicMessages:
		return prepareClaudeTaskHome(home, resolved, stageInstructions)
	case runnerv1semantic.ModelProtocolOpenAIResponses:
		return prepareCodexTaskHome(home, resolved, stageInstructions)
	default:
		return nil
	}
}

func prepareClaudeTaskHome(home string, resolved harness.Model, stageInstructions string) error {
	raw, err := agentruntime.ClaudeSettingsJSON(resolved.BaseURL, resolved.ModelID, runnerv1semantic.RunnerModelAPIKeyEnv, resolved.MaxOutputTokens)
	if err != nil {
		return fmt.Errorf("encode Claude Code settings: %w", err)
	}
	if err := replacePrivateFile(filepath.Join(home, ".claude", "settings.json"), raw); err != nil {
		return fmt.Errorf("materialize Claude Code settings: %w", err)
	}
	if err := replacePrivateFile(filepath.Join(home, ".claude", "CLAUDE.md"), []byte(stageInstructions)); err != nil {
		return fmt.Errorf("materialize Claude Code Stage instructions: %w", err)
	}
	return nil
}

func prepareCodexTaskHome(home string, resolved harness.Model, stageInstructions string) error {
	modelName, _ := json.Marshal(resolved.ModelID)
	baseURL, _ := json.Marshal(resolved.BaseURL)
	instructions, _ := json.Marshal(systemskills.CodeNavigationInstructions)
	content := fmt.Appendf(nil, "model = %s\ndeveloper_instructions = %s\nmodel_provider = \"%s\"\n", modelName, instructions, codexGatewayProviderID)
	for _, providerID := range []string{codexGatewayProviderID, legacyCodexGatewayProviderID} {
		content = fmt.Appendf(content, "\n[model_providers.%s]\nname = \"Fusion LLM Gateway\"\nbase_url = %s\nenv_key = \"%s\"\nwire_api = \"responses\"\nrequires_openai_auth = false\n", providerID, baseURL, runnerv1semantic.RunnerModelAPIKeyEnv)
	}
	content = append(content, []byte("\n[memories]\ngenerate_memories = false\nuse_memories = false\n")...)
	if err := replacePrivateFile(filepath.Join(home, ".codex", "config.toml"), content); err != nil {
		return fmt.Errorf("materialize Codex settings: %w", err)
	}
	if err := replacePrivateFile(filepath.Join(home, ".codex", "AGENTS.md"), []byte(stageInstructions)); err != nil {
		return fmt.Errorf("materialize Codex Stage instructions: %w", err)
	}
	return nil
}

func preparePiTaskHome(home string, resolved harness.Model, stageInstructions string) error {
	piRoute := piconfig.Route{ProviderID: piconfig.ProviderID, ModelID: resolved.ModelID}
	piFiles, err := piconfig.Build(piconfig.Request{
		Models:  []piconfig.Model{{Route: piRoute, BaseURL: resolved.BaseURL, Protocol: resolved.Protocol, APIKeyEnvironment: runnerv1semantic.RunnerModelAPIKeyEnv, ContextWindowTokens: resolved.ContextWindowTokens, MaxOutputTokens: resolved.MaxOutputTokens, Inputs: slices.Clone(resolved.InputModalities)}},
		Primary: piRoute,
	})
	if err != nil {
		return fmt.Errorf("build Pi configuration: %w", err)
	}
	for _, file := range piFiles {
		if err := replacePrivateFile(filepath.Join(home, ".pi", "agent", file.Path), file.Content); err != nil {
			return fmt.Errorf("materialize Pi %s: %w", file.Path, err)
		}
	}
	if err := replacePrivateFile(filepath.Join(home, ".pi", "agent", "AGENTS.md"), []byte(stageInstructions)); err != nil {
		return fmt.Errorf("materialize Pi Stage instructions: %w", err)
	}
	return nil
}

func prepareQwenTaskHome(home string, resolved harness.Model, stageInstructions string) error {
	if err := qwenconfig.Write(filepath.Join(home, ".qwen"), nativeConfigModel(resolved)); err != nil {
		return fmt.Errorf("materialize Qwen Code settings: %w", err)
	}
	if err := replacePrivateFile(filepath.Join(home, ".qwen", "AGENTS.md"), []byte(stageInstructions)); err != nil {
		return fmt.Errorf("materialize Qwen Code Stage instructions: %w", err)
	}
	return nil
}

func replacePrivateFile(filename string, content []byte) error {
	directory := filepath.Dir(filename)
	temporary, err := os.CreateTemp(directory, ".fusion-agent-config-*")
	if err != nil {
		return err
	}
	temporaryName := temporary.Name()
	defer func() { _ = os.Remove(temporaryName) }()
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(content); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryName, filename)
}
