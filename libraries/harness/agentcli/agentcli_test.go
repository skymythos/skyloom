package agentcli_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"

	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentcli"
)

func TestInstallArtifactConfigurationInstallsSourceSkillExecutable(t *testing.T) {
	home := t.TempDir()
	plan := agentcli.Plan{Version: agentcli.SchemaV1, Entries: []agentcli.Entry{{CLI: "codex", Generation: "g1", ModelID: "model", BaseURL: "https://gateway.example/v1", Protocol: agentcli.ProtocolOpenAIResponses, APIKeyEnv: agentcli.APIKeyEnvFor("codex")}}}
	environment, err := agentcli.Materialize(home, plan, agentcli.DefaultRegistry())
	if err != nil {
		t.Fatal(err)
	}
	content, _ := json.Marshal(map[string]any{"files": []map[string]any{{"path": "SKILL.md", "contentBase64": base64.StdEncoding.EncodeToString([]byte("# Installed")), "mode": 384}, {"path": "bin/run", "contentBase64": "", "mode": 448}}})
	payload := artifactruntime.Payload{EnvironmentID: "env", Configurations: []artifactruntime.Configuration{{Binding: artifactruntime.Binding{Kind: "skill", ID: "public/source", Version: "1.0.0"}, Digest: strings.Repeat("b", 64), SourceDigest: strings.Repeat("a", 64), Content: content}}}
	if err := agentcli.InstallArtifactConfiguration(home, payload, environment); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(environment["CODEX_HOME"], "skills"))
	if err != nil || len(entries) != 5 {
		t.Fatalf("skills=%v err=%v", entries, err)
	}
	info, err := os.Stat(filepath.Join(environment["CODEX_HOME"], "skills", nonSystemSkillName(t, entries), "bin", "run"))
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("executable mode=%v err=%v", info.Mode(), err)
	}
}

func TestMaterializeArtifactConfigurationWritesSkillToNativeHomes(t *testing.T) {
	for _, target := range []struct{ cli, env string }{{"pi", "PI_CODING_AGENT_DIR"}, {"deepseek", "DSH_HOME"}, {"qwen", "QWEN_HOME"}} {
		t.Run(target.cli, func(t *testing.T) {
			home := t.TempDir()
			plan := agentcli.Plan{Version: agentcli.SchemaV1, Entries: []agentcli.Entry{{CLI: target.cli, Generation: "g1", ModelID: "model", BaseURL: "https://gateway.example/v1", Protocol: agentcli.ProtocolOpenAIChatCompletions, APIKeyEnv: agentcli.APIKeyEnvFor(target.cli), RuntimeCapabilities: modelv1.RuntimeCapabilities{ContextWindowTokens: 128000, MaxOutputTokens: 4096}}}}
			environment, err := agentcli.Materialize(home, plan, agentcli.DefaultRegistry())
			if err != nil {
				t.Fatal(err)
			}
			content, _ := json.Marshal(map[string]any{"files": []map[string]string{{"path": "SKILL.md", "content": "# Selected Skill"}}})
			payload := artifactruntime.Payload{EnvironmentID: "env", Configurations: []artifactruntime.Configuration{{Binding: artifactruntime.Binding{Kind: "skill", ID: "public/selected-skill", Version: "1.0.0", TemplateVersion: "1"}, SnapshotID: "snapshot", Digest: strings.Repeat("a", 64), Content: content}}}
			if err := agentcli.MaterializeArtifactConfiguration(home, payload, environment); err != nil {
				t.Fatal(err)
			}
			entries, err := os.ReadDir(filepath.Join(environment[target.env], "skills"))
			if err != nil || len(entries) != 5 {
				t.Fatalf("skills=%v err=%v", entries, err)
			}
			path := filepath.Join(environment[target.env], "skills", nonSystemSkillName(t, entries), "SKILL.md")
			contentBytes, err := os.ReadFile(path)
			if err != nil || string(contentBytes) != "# Selected Skill" {
				t.Fatalf("Skill=%q err=%v", contentBytes, err)
			}
		})
	}
}

func TestInstallArtifactConfigurationRollsBackWhenLedgerCommitFails(t *testing.T) {
	home := t.TempDir()
	plan := agentcli.Plan{Version: agentcli.SchemaV1, Entries: []agentcli.Entry{{CLI: "codex", Generation: "g1", ModelID: "model", BaseURL: "https://gateway.example/v1", Protocol: agentcli.ProtocolOpenAIResponses, APIKeyEnv: agentcli.APIKeyEnvFor("codex")}}}
	environment, err := agentcli.Materialize(home, plan, agentcli.DefaultRegistry())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(environment["CODEX_HOME"], "config.toml")
	before, _ := os.ReadFile(path)
	content := json.RawMessage(`{"mcpServers":{"jira":{"url":"https://jira.example/mcp"}}}`)
	payload := artifactruntime.Payload{EnvironmentID: "env", Configurations: []artifactruntime.Configuration{{Binding: artifactruntime.Binding{Kind: "mcp", ID: "public/jira", Version: "1.0.0", TemplateVersion: "1"}, SnapshotID: "snapshot", Digest: strings.Repeat("a", 64), Content: content}}}
	if err := agentcli.InstallArtifactConfigurationWithCommit(home, payload, environment, func() error { return errors.New("ledger unavailable") }); err == nil {
		t.Fatal("expected ledger commit failure")
	}
	after, _ := os.ReadFile(path)
	if string(after) != string(before) {
		t.Fatal("CLI config changed despite ledger rollback")
	}
}

func TestValidateInstallationConfigurationRejectsMCPNameAcrossArtifacts(t *testing.T) {
	configuration := func(id string) artifactruntime.Configuration {
		return artifactruntime.Configuration{Binding: artifactruntime.Binding{Kind: "mcp", ID: id, Version: "1", TemplateVersion: "1"}, SnapshotID: "snapshot", Digest: strings.Repeat("a", 64), Content: json.RawMessage(`{"mcpServers":{"shared":{"url":"https://mcp.example/mcp"}}}`)}
	}
	payload := artifactruntime.Payload{EnvironmentID: "env", Configurations: []artifactruntime.Configuration{configuration("one"), configuration("two")}}
	if err := agentcli.ValidateInstallationConfiguration(payload); err == nil {
		t.Fatal("duplicate MCP server name was accepted")
	}
}

func TestParsePlanRejectsUnknownFieldsAndUnsafeEntries(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		`{"version":"v1","entries":[],"apiKey":"must-not-be-accepted"}`,
		`{"version":"v1","entries":[]} {"version":"v1","entries":[]}`,
		`{"version":"v2","entries":[]}`,
		`{"version":"v1","entries":[{"cli":"codex","generation":"../escape","modelId":"gpt-test","baseUrl":"https://gateway.example/v1","protocol":"openai-responses","apiKeyEnv":"FUSION_DEVELOPMENT_AGENT_CLI_CODEX_API_KEY"}]}`,
		`{"version":"v1","entries":[{"cli":"codex","generation":"g1","modelId":"gpt-test","baseUrl":"https://gateway.example/v1","protocol":"openai-responses","apiKeyEnv":"OPENAI_API_KEY"}]}`,
	} {
		if _, err := agentcli.ParsePlan([]byte(raw)); err == nil {
			t.Fatalf("ParsePlan(%s) succeeded", raw)
		}
	}
}

func TestMaterializeBuiltinConfigsWithoutPersistingKey(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	plan := agentcli.Plan{Version: agentcli.SchemaV1, Entries: []agentcli.Entry{
		{CLI: "codex", Generation: "profile-1-gateway-2-credential-3", ModelID: "gpt-test", BaseURL: "https://gateway.example/v1", Protocol: agentcli.ProtocolOpenAIResponses, APIKeyEnv: agentcli.APIKeyEnvFor("codex")},
		{CLI: "claude", Generation: "profile-2-gateway-2-credential-3", ModelID: "claude-test", BaseURL: "https://gateway.example/anthropic", Protocol: agentcli.ProtocolAnthropicMessages, APIKeyEnv: agentcli.APIKeyEnvFor("claude")},
		{CLI: "pi", Generation: "profile-3-gateway-2-credential-3", ModelID: "pi-test", BaseURL: "https://gateway.example/v1", Protocol: agentcli.ProtocolOpenAIChatCompletions, APIKeyEnv: agentcli.APIKeyEnvFor("pi")},
		{CLI: "qwen", Generation: "profile-4-gateway-2-credential-3", ModelID: "qwen-test", BaseURL: "https://gateway.example/v1", Protocol: agentcli.ProtocolOpenAIChatCompletions, APIKeyEnv: agentcli.APIKeyEnvFor("qwen")},
	}}
	env, err := agentcli.Materialize(home, plan, agentcli.DefaultRegistry())
	if err != nil {
		t.Fatal(err)
	}
	codexHome := filepath.Join(home, ".fusion", "agent-cli", "codex", plan.Entries[0].Generation)
	claudeHome := filepath.Join(home, ".fusion", "agent-cli", "claude", plan.Entries[1].Generation)
	piHome := filepath.Join(home, ".fusion", "agent-cli", "pi", plan.Entries[2].Generation)
	qwenHome := filepath.Join(home, ".fusion", "agent-cli", "qwen", plan.Entries[3].Generation)
	if env["CODEX_HOME"] != codexHome || env["CLAUDE_CONFIG_DIR"] != claudeHome || env["PI_CODING_AGENT_DIR"] != piHome || env["QWEN_HOME"] != qwenHome {
		t.Fatalf("environment = %#v", env)
	}
	codex, err := os.ReadFile(filepath.Join(codexHome, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(codex), `env_key = "FUSION_DEVELOPMENT_AGENT_CLI_CODEX_API_KEY"`) || strings.Contains(string(codex), "fixture-secret") {
		t.Fatalf("Codex config = %s", codex)
	}
	var config map[string]any
	if err := toml.Unmarshal(codex, &config); err != nil {
		t.Fatal(err)
	}
	if config["web_search"] != "disabled" {
		t.Fatal("Codex must only send tools supported by the managed model gateway")
	}
	policy, _ := config["developer_instructions"].(string)
	if !strings.Contains(policy, "skymythos-codegraph") {
		t.Fatal("受管终端缺少顶层 CodeGraph developer 指令")
	}
	claude, err := os.ReadFile(filepath.Join(claudeHome, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(claude), `"apiKeyHelper": "printf %s \"$FUSION_DEVELOPMENT_AGENT_CLI_CLAUDE_API_KEY\""`) || strings.Contains(string(claude), "fixture-secret") {
		t.Fatalf("Claude config = %s", claude)
	}
	piModels, err := os.ReadFile(filepath.Join(piHome, "models.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{`"api": "openai-completions"`, `"apiKey": "$FUSION_DEVELOPMENT_AGENT_CLI_PI_API_KEY"`, `"id": "pi-test"`} {
		if !strings.Contains(string(piModels), expected) {
			t.Fatalf("Pi models config missing %s: %s", expected, piModels)
		}
	}
	if strings.Contains(string(piModels), "fixture-secret") {
		t.Fatal("Pi config persisted a secret")
	}
	for _, path := range []string{
		filepath.Join(home, ".fusion"),
		filepath.Join(home, ".fusion", "agent-cli"),
		filepath.Join(home, ".fusion", "agent-cli", "codex"),
		filepath.Join(home, ".fusion", "agent-cli", "claude"),
		filepath.Join(home, ".fusion", "agent-cli", "pi"),
		codexHome,
		claudeHome,
		piHome,
	} {
		info, statErr := os.Stat(path)
		if statErr != nil || info.Mode().Perm() != 0o700 {
			t.Fatalf("directory %s mode = %v, %v", path, info.Mode().Perm(), statErr)
		}
	}
	for _, path := range []string{filepath.Join(codexHome, "config.toml"), filepath.Join(claudeHome, "settings.json"), filepath.Join(piHome, "models.json")} {
		info, statErr := os.Stat(path)
		if statErr != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("file %s mode = %v, %v", path, info.Mode().Perm(), statErr)
		}
	}
}

type syntheticAdapter struct{}

func (syntheticAdapter) CLI() string         { return "synthetic" }
func (syntheticAdapter) Protocols() []string { return []string{"synthetic-v1"} }
func (syntheticAdapter) Configure(entry agentcli.Entry) (agentcli.Configuration, error) {
	return agentcli.Configuration{Files: []agentcli.File{{Path: "config.txt", Content: []byte(entry.ModelID)}}, Environment: map[string]string{"SYNTHETIC_HOME": "${CONFIG_DIR}"}}, nil
}

func TestRegistryAcceptsSyntheticAdapterWithoutChangingMaterializer(t *testing.T) {
	t.Parallel()
	plan := agentcli.Plan{Version: agentcli.SchemaV1, Entries: []agentcli.Entry{{CLI: "synthetic", Generation: "generation-1", ModelID: "model", BaseURL: "https://gateway.example/v1", Protocol: "synthetic-v1", APIKeyEnv: agentcli.APIKeyEnvFor("synthetic")}}}
	registry, err := agentcli.NewRegistry(syntheticAdapter{})
	if err != nil {
		t.Fatal(err)
	}
	env, err := agentcli.Materialize(t.TempDir(), plan, registry)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(env["SYNTHETIC_HOME"], "/.fusion/agent-cli/synthetic/generation-1") {
		t.Fatalf("environment = %#v", env)
	}
}

func TestInstallArtifactConfigurationInstallsQwenMCPWithHTTPURLAndPreservesOnRematerialize(t *testing.T) {
	home := t.TempDir()
	plan := agentcli.Plan{Version: agentcli.SchemaV1, Entries: []agentcli.Entry{{CLI: "qwen", Generation: "g1", ModelID: "qwen3-coder-plus", BaseURL: "https://gateway.example/v1", Protocol: agentcli.ProtocolOpenAIChatCompletions, APIKeyEnv: agentcli.APIKeyEnvFor("qwen")}}}
	environment, err := agentcli.Materialize(home, plan, agentcli.DefaultRegistry())
	if err != nil {
		t.Fatal(err)
	}
	payload := artifactruntime.Payload{EnvironmentID: "env", Configurations: []artifactruntime.Configuration{{Binding: artifactruntime.Binding{Kind: "mcp", ID: "public/jira", Version: "1.0.0", TemplateVersion: "1"}, SnapshotID: "snapshot", Digest: strings.Repeat("a", 64), Content: json.RawMessage(`{"mcpServers":{"jira":{"url":"https://jira.example/mcp"}}}`)}}}
	if err := agentcli.InstallArtifactConfiguration(home, payload, environment); err != nil {
		t.Fatal(err)
	}
	qwenSettings, err := os.ReadFile(filepath.Join(environment["QWEN_HOME"], "settings.json"))
	if err != nil || !strings.Contains(string(qwenSettings), `"httpUrl": "https://jira.example/mcp"`) {
		t.Fatalf("Qwen MCP settings = %s, err = %v", qwenSettings, err)
	}
	if _, err := agentcli.Materialize(home, plan, agentcli.DefaultRegistry()); err != nil {
		t.Fatal(err)
	}
	qwenSettings, err = os.ReadFile(filepath.Join(environment["QWEN_HOME"], "settings.json"))
	if err != nil || !strings.Contains(string(qwenSettings), `"httpUrl": "https://jira.example/mcp"`) {
		t.Fatalf("Qwen MCP settings lost after rematerialize: %s, err = %v", qwenSettings, err)
	}
}

func nonSystemSkillName(t *testing.T, entries []os.DirEntry) string {
	t.Helper()
	found := map[string]bool{}
	custom := ""
	for _, entry := range entries {
		found[entry.Name()] = true
		if entry.Name() != "skymythos-codegraph" && entry.Name() != "skymythos-kg-query" && entry.Name() != "skymythos-platform-cli" && entry.Name() != "skymythos-connector-authorization" {
			custom = entry.Name()
		}
	}
	if !found["skymythos-codegraph"] || !found["skymythos-kg-query"] || !found["skymythos-platform-cli"] || !found["skymythos-connector-authorization"] || custom == "" {
		t.Fatalf("missing default or selected Skill: %v", found)
	}
	return custom
}
