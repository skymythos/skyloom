package development

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentcli"
)

func TestMaterializeAgentCLIFromEnvironmentSetsNativeCLIHomes(t *testing.T) {
	t.Parallel()
	plan := agentcli.Plan{Version: agentcli.SchemaV1, Entries: []agentcli.Entry{{CLI: "codex", Generation: "generation-1", ModelID: "gpt-test", BaseURL: "https://gateway.example/v1", Protocol: agentcli.ProtocolOpenAIResponses, APIKeyEnv: agentcli.APIKeyEnvFor("codex")}}}
	raw, err := plan.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	set := map[string]string{}
	err = materializeAgentCLIFromEnvironment(t.TempDir(), func(name string) (string, bool) {
		if name == agentcli.PlanEnvironment {
			return string(raw), true
		}
		return "", false
	}, func(name, value string) error {
		set[name] = value
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if set["CODEX_HOME"] == "" {
		t.Fatalf("native Codex home was not exported: %#v", set)
	}
}

func TestMaterializeArtifactConfigurationConsumesSecretAndConfiguresNativeCLIs(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	plan := agentcli.Plan{Version: agentcli.SchemaV1, Entries: []agentcli.Entry{
		{CLI: "codex", Generation: "generation-1", ModelID: "gpt-test", BaseURL: "https://gateway.example/v1", Protocol: agentcli.ProtocolOpenAIResponses, APIKeyEnv: agentcli.APIKeyEnvFor("codex")},
		{CLI: "claude", Generation: "generation-1", ModelID: "claude-test", BaseURL: "https://gateway.example/v1", Protocol: agentcli.ProtocolAnthropicMessages, APIKeyEnv: agentcli.APIKeyEnvFor("claude")},
		{CLI: "qwen", Generation: "generation-1", ModelID: "qwen-test", BaseURL: "https://gateway.example/v1", Protocol: agentcli.ProtocolOpenAIChatCompletions, APIKeyEnv: agentcli.APIKeyEnvFor("qwen")},
	}}
	planJSON, err := plan.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	skill, _ := json.Marshal(map[string]any{"files": []map[string]string{{"path": "SKILL.md", "content": "# Private skill\n"}}})
	mcp, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"docs": map[string]any{"url": "https://mcp.example/v1", "headers": map[string]string{"Authorization": "Bearer private-token"}}}})
	payload := artifactruntime.Payload{EnvironmentID: "environment-a", Configurations: []artifactruntime.Configuration{
		{Binding: artifactruntime.Binding{Kind: "skill", ID: "private-skill", Version: "1.0.0", TemplateVersion: "v1"}, SnapshotID: "snapshot-skill", Digest: strings.Repeat("a", 64), Content: skill},
		{Binding: artifactruntime.Binding{Kind: "mcp", ID: "private-mcp", Version: "1.0.0", TemplateVersion: "v1"}, SnapshotID: "snapshot-mcp", Digest: strings.Repeat("b", 64), Content: mcp},
	}}
	raw, err := artifactruntime.Encode(payload)
	if err != nil {
		t.Fatal(err)
	}
	environment := map[string]string{agentcli.PlanEnvironment: string(planJSON), artifactruntime.SecretEnvironment: string(raw)}
	lookup := func(name string) (string, bool) { value, ok := environment[name]; return value, ok }
	if err := materializeAgentCLIFromEnvironment(home, lookup, func(name, value string) error { environment[name] = value; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := materializeArtifactConfigurationFromEnvironment(home, lookup, func(name string) error { delete(environment, name); return nil }); err != nil {
		t.Fatal(err)
	}
	if _, exists := environment[artifactruntime.SecretEnvironment]; exists {
		t.Fatal("artifact runtime secret remained in process environment")
	}
	codexConfig, err := os.ReadFile(filepath.Join(environment["CODEX_HOME"], "config.toml"))
	if err != nil || !strings.Contains(string(codexConfig), `[mcp_servers.docs]`) || !strings.Contains(string(codexConfig), "Bearer private-token") {
		t.Fatalf("Codex MCP configuration = %q, %v", codexConfig, err)
	}
	claudeConfig, err := os.ReadFile(filepath.Join(environment["CLAUDE_CONFIG_DIR"], ".claude.json"))
	if err != nil || !strings.Contains(string(claudeConfig), `"mcpServers"`) {
		t.Fatalf("Claude MCP configuration = %q, %v", claudeConfig, err)
	}
	qwenConfig, err := os.ReadFile(filepath.Join(environment["QWEN_HOME"], "settings.json"))
	if err != nil || !strings.Contains(string(qwenConfig), `"httpUrl": "https://mcp.example/v1"`) {
		t.Fatalf("Qwen MCP configuration = %q, %v", qwenConfig, err)
	}
	for _, cliHome := range []string{environment["CODEX_HOME"], environment["CLAUDE_CONFIG_DIR"], environment["QWEN_HOME"]} {
		entries, readErr := os.ReadDir(filepath.Join(cliHome, "skills"))
		if readErr != nil || len(entries) != 5 {
			t.Fatalf("native Skill entries = %#v, %v", entries, readErr)
		}
		filename := filepath.Join(cliHome, "skills", selectedSkillName(t, entries), "SKILL.md")
		info, statErr := os.Stat(filename)
		if statErr != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("private Skill file %s mode=%v err=%v", filename, info.Mode(), statErr)
		}
		if err := os.WriteFile(filepath.Join(cliHome, "skills", selectedSkillName(t, entries), "stale.txt"), []byte("stale"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := agentcli.MaterializeArtifactConfiguration(home, payload, map[string]string{"CODEX_HOME": environment["CODEX_HOME"], "CLAUDE_CONFIG_DIR": environment["CLAUDE_CONFIG_DIR"]}); err != nil {
		t.Fatal(err)
	}
	updatedCodex, err := os.ReadFile(filepath.Join(environment["CODEX_HOME"], "config.toml"))
	if err != nil || strings.Count(string(updatedCodex), "[mcp_servers.docs]\n") != 1 {
		t.Fatalf("idempotent Codex MCP configuration = %q, %v", updatedCodex, err)
	}
	for _, cliHome := range []string{environment["CODEX_HOME"], environment["CLAUDE_CONFIG_DIR"]} {
		entries, _ := os.ReadDir(filepath.Join(cliHome, "skills"))
		if _, err := os.Stat(filepath.Join(cliHome, "skills", selectedSkillName(t, entries), "stale.txt")); !os.IsNotExist(err) {
			t.Fatalf("stale Skill file remained: %v", err)
		}
	}
}

func TestMaterializeArtifactConfigurationRejectsAgentCardAfterUnsettingSecret(t *testing.T) {
	t.Parallel()
	payload := artifactruntime.Payload{EnvironmentID: "environment-a", Configurations: []artifactruntime.Configuration{{Binding: artifactruntime.Binding{Kind: "agent", ID: "agent-a", Version: "1.0.0", TemplateVersion: "v1"}, SnapshotID: "snapshot-agent", Digest: strings.Repeat("a", 64), Content: json.RawMessage(`{}`)}}}
	raw, err := artifactruntime.Encode(payload)
	if err != nil {
		t.Fatal(err)
	}
	environment := map[string]string{artifactruntime.SecretEnvironment: string(raw), "CODEX_HOME": t.TempDir()}
	err = materializeArtifactConfigurationFromEnvironment(t.TempDir(), func(name string) (string, bool) { value, ok := environment[name]; return value, ok }, func(name string) error { delete(environment, name); return nil })
	if err == nil || !strings.Contains(err.Error(), "cannot be materialized") {
		t.Fatalf("agent card error = %v", err)
	}
	if _, exists := environment[artifactruntime.SecretEnvironment]; exists {
		t.Fatal("artifact runtime secret remained after rejected payload")
	}
}

func TestMaterializeAgentCLIFromEnvironmentRejectsInvalidPlan(t *testing.T) {
	t.Parallel()
	err := materializeAgentCLIFromEnvironment(t.TempDir(), func(string) (string, bool) {
		return `{"version":"v2","entries":[]}`, true
	}, func(string, string) error { return nil })
	if err == nil {
		t.Fatal("invalid Agent CLI plan was accepted")
	}
}

func selectedSkillName(t *testing.T, entries []os.DirEntry) string {
	t.Helper()
	found := map[string]bool{}
	selected := ""
	for _, entry := range entries {
		found[entry.Name()] = true
		if entry.Name() != "skymythos-codegraph" && entry.Name() != "skymythos-kg-query" && entry.Name() != "skymythos-platform-cli" && entry.Name() != "skymythos-connector-authorization" {
			selected = entry.Name()
		}
	}
	if !found["skymythos-codegraph"] || !found["skymythos-kg-query"] || !found["skymythos-platform-cli"] || !found["skymythos-connector-authorization"] || selected == "" {
		t.Fatalf("missing default or selected Skill: %v", found)
	}
	return selected
}

func TestDefaultSystemSkillsWithoutAgentCLIPlan(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	if err := materializeAgentCLIFromEnvironment(home, func(string) (string, bool) { return "", false }, func(string, string) error { t.Fatal("unexpected environment override"); return nil }); err != nil {
		t.Fatal(err)
	}
	for _, cli := range []string{".codex", ".claude", filepath.Join(".pi", "agent")} {
		for _, skill := range []string{"skymythos-codegraph", "skymythos-kg-query", "skymythos-platform-cli", "skymythos-connector-authorization"} {
			if _, err := os.Stat(filepath.Join(home, cli, "skills", skill, "SKILL.md")); err != nil {
				t.Fatal(err)
			}
		}
	}
}
