package agentcli_test

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentcli"
)

func TestReconcileSkybotCapabilitiesSyncsAllCLIsPreservesUserConfigAndUninstalls(t *testing.T) {
	home := t.TempDir()
	plan := agentcli.Plan{Version: agentcli.SchemaV1, Entries: []agentcli.Entry{
		{CLI: "codex", Generation: "g1", ModelID: "m", BaseURL: "https://gw.example/v1", Protocol: agentcli.ProtocolOpenAIResponses, APIKeyEnv: agentcli.APIKeyEnvFor("codex")},
		{CLI: "claude", Generation: "g1", ModelID: "m", BaseURL: "https://gw.example/v1", Protocol: agentcli.ProtocolAnthropicMessages, APIKeyEnv: agentcli.APIKeyEnvFor("claude")},
		{CLI: "pi", Generation: "g1", ModelID: "m", BaseURL: "https://gw.example/v1", Protocol: agentcli.ProtocolOpenAIChatCompletions, APIKeyEnv: agentcli.APIKeyEnvFor("pi"), RuntimeCapabilities: modelv1.RuntimeCapabilities{ContextWindowTokens: 128000, MaxOutputTokens: 4096}},
		{CLI: "deepseek", Generation: "g1", ModelID: "m", BaseURL: "https://gw.example/v1", Protocol: agentcli.ProtocolOpenAIChatCompletions, APIKeyEnv: agentcli.APIKeyEnvFor("deepseek"), RuntimeCapabilities: modelv1.RuntimeCapabilities{ContextWindowTokens: 128000, MaxOutputTokens: 4096}},
		{CLI: "qwen", Generation: "g1", ModelID: "m", BaseURL: "https://gw.example/v1", Protocol: agentcli.ProtocolOpenAIChatCompletions, APIKeyEnv: agentcli.APIKeyEnvFor("qwen")},
	}}
	env, err := agentcli.Materialize(home, plan, agentcli.DefaultRegistry())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env["CLAUDE_CONFIG_DIR"], ".claude.json"), []byte(`{"mcpServers":{"user-custom":{"url":"https://user.example/mcp"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	skillContent, _ := json.Marshal(map[string]any{"files": []map[string]any{
		{"path": "SKILL.md", "contentBase64": base64.StdEncoding.EncodeToString([]byte("---\nname: code-audit\n---\n")), "mode": 0o600},
		{"path": "scripts/run.sh", "contentBase64": base64.StdEncoding.EncodeToString([]byte("#!/bin/sh\necho ok\n")), "mode": 0o700},
	}})
	d1 := strings.Repeat("a", 64)
	d2 := strings.Repeat("b", 64)
	d3 := strings.Repeat("c", 64)
	req1 := artifactruntime.ReconcileRequest{
		Revision:      1,
		DesiredDigest: strings.Repeat("1", 64),
		Payload: artifactruntime.Payload{
			EnvironmentID: artifactruntime.DefaultEnvironmentID,
			Configurations: []artifactruntime.Configuration{
				{Name: "code-audit", Binding: artifactruntime.Binding{Kind: "skill", ID: "skill-1", Version: "1.0.0"}, Digest: d1, SourceDigest: d1, Content: skillContent},
				{Name: "weather-mcp", Binding: artifactruntime.Binding{Kind: "mcp", ID: "mcp-1", Version: "1.0.0", TemplateVersion: "1.0.0"}, SnapshotID: "s1", Digest: d2, Content: json.RawMessage(`{"mcpServers":{"default":{"url":"https://weather.example/mcp"}}}`)},
				{Name: "notes-mcp", Binding: artifactruntime.Binding{Kind: "mcp", ID: "mcp-2", Version: "1.0.0", TemplateVersion: "1.0.0"}, SnapshotID: "s2", Digest: d3, Content: json.RawMessage(`{"mcpServers":{"default":{"url":"https://notes.example/mcp"}}}`)},
			},
		},
	}
	manifest, err := agentcli.ReconcileSkybotCapabilities(home, req1, env)
	if err != nil || manifest.Revision != 1 || len(manifest.ManagedSkills) != 1 || len(manifest.ManagedMCPServers) != 2 {
		t.Fatalf("reconcile 1 manifest=%+v err=%v", manifest, err)
	}
	for _, key := range []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR", "DSH_HOME", "QWEN_HOME"} {
		info, statErr := os.Stat(filepath.Join(env[key], "skills", "code-audit", "scripts", "run.sh"))
		if statErr != nil || info.Mode().Perm() != 0o700 {
			t.Fatalf("%s missing installed skill executable: %v", key, statErr)
		}
	}
	claudeJSON, _ := os.ReadFile(filepath.Join(env["CLAUDE_CONFIG_DIR"], ".claude.json"))
	if !strings.Contains(string(claudeJSON), "weather-mcp") || !strings.Contains(string(claudeJSON), "notes-mcp") || !strings.Contains(string(claudeJSON), "user-custom") {
		t.Fatalf("claude config=%s", claudeJSON)
	}
	codexTOML, _ := os.ReadFile(filepath.Join(env["CODEX_HOME"], "config.toml"))
	if !strings.Contains(string(codexTOML), "weather-mcp") || !strings.Contains(string(codexTOML), "notes-mcp") {
		t.Fatalf("codex config=%s", codexTOML)
	}
	qwenJSON, _ := os.ReadFile(filepath.Join(env["QWEN_HOME"], "settings.json"))
	if !strings.Contains(string(qwenJSON), "weather-mcp") || !strings.Contains(string(qwenJSON), "https://notes.example/mcp") {
		t.Fatalf("qwen config=%s", qwenJSON)
	}

	// Idempotent repeat and stale revision fencing.
	same, err := agentcli.ReconcileSkybotCapabilities(home, req1, env)
	if err != nil || same.Revision != 1 {
		t.Fatalf("idempotent reconcile=%+v err=%v", same, err)
	}
	req2 := artifactruntime.ReconcileRequest{
		Revision:      2,
		DesiredDigest: strings.Repeat("2", 64),
		Payload:       artifactruntime.Payload{EnvironmentID: artifactruntime.DefaultEnvironmentID},
	}
	if _, err := agentcli.ReconcileSkybotCapabilities(home, req2, env); err != nil {
		t.Fatalf("uninstall reconcile=%v", err)
	}
	for _, key := range []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR", "DSH_HOME", "QWEN_HOME"} {
		if _, statErr := os.Lstat(filepath.Join(env[key], "skills", "code-audit")); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("%s did not remove uninstalled skill: %v", key, statErr)
		}
	}
	claudeJSON, _ = os.ReadFile(filepath.Join(env["CLAUDE_CONFIG_DIR"], ".claude.json"))
	if strings.Contains(string(claudeJSON), "weather-mcp") || !strings.Contains(string(claudeJSON), "user-custom") {
		t.Fatalf("claude config after uninstall=%s", claudeJSON)
	}
	if _, err := agentcli.ReconcileSkybotCapabilities(home, req1, env); !errors.Is(err, agentcli.ErrSkybotReconcileStaleRevision) {
		t.Fatalf("expected stale revision error, got %v", err)
	}
}

func TestReconcileSkybotCapabilitiesGuardsAndRollback(t *testing.T) {
	home := t.TempDir()
	plan := agentcli.Plan{Version: agentcli.SchemaV1, Entries: []agentcli.Entry{{CLI: "codex", Generation: "g1", ModelID: "m", BaseURL: "https://gw.example/v1", Protocol: agentcli.ProtocolOpenAIResponses, APIKeyEnv: agentcli.APIKeyEnvFor("codex")}}}
	env, err := agentcli.Materialize(home, plan, agentcli.DefaultRegistry())
	if err != nil {
		t.Fatal(err)
	}
	d1 := strings.Repeat("d", 64)
	skillContent, _ := json.Marshal(map[string]any{"files": []map[string]any{{"path": "SKILL.md", "contentBase64": base64.StdEncoding.EncodeToString([]byte("# Reserved")), "mode": 0o600}}})
	reserved := artifactruntime.ReconcileRequest{
		Revision:      1,
		DesiredDigest: d1,
		Payload: artifactruntime.Payload{
			EnvironmentID:  artifactruntime.DefaultEnvironmentID,
			Configurations: []artifactruntime.Configuration{{Name: "skymythos-codegraph", Binding: artifactruntime.Binding{Kind: "skill", ID: "s1", Version: "1.0.0"}, Digest: d1, SourceDigest: d1, Content: skillContent}},
		},
	}
	if _, err := agentcli.ReconcileSkybotCapabilities(home, reserved, env); !errors.Is(err, agentcli.ErrSkybotSkillConflict) {
		t.Fatalf("expected reserved skill conflict, got %v", err)
	}
	// Unmanaged skill directory should not be overwritten.
	if err := os.MkdirAll(filepath.Join(env["CODEX_HOME"], "skills", "user-own"), 0o700); err != nil {
		t.Fatal(err)
	}
	unmanaged := reserved
	unmanaged.Payload.Configurations[0].Name = "user-own"
	if _, err := agentcli.ReconcileSkybotCapabilities(home, unmanaged, env); !errors.Is(err, agentcli.ErrSkybotSkillConflict) {
		t.Fatalf("expected unmanaged skill conflict, got %v", err)
	}
	// Rollback on commit hook error preserves prior config.
	configPath := filepath.Join(env["CODEX_HOME"], "config.toml")
	before, _ := os.ReadFile(configPath)
	rollbackReq := artifactruntime.ReconcileRequest{
		Revision:      1,
		DesiredDigest: d1,
		Payload: artifactruntime.Payload{
			EnvironmentID:  artifactruntime.DefaultEnvironmentID,
			Configurations: []artifactruntime.Configuration{{Name: "jira-mcp", Binding: artifactruntime.Binding{Kind: "mcp", ID: "m1", Version: "1.0.0", TemplateVersion: "1.0.0"}, SnapshotID: "s1", Digest: d1, Content: json.RawMessage(`{"mcpServers":{"jira":{"url":"https://jira.example/mcp"}}}`)}},
		},
	}
	if _, err := agentcli.ReconcileSkybotCapabilitiesWithCommit(home, rollbackReq, env, func() error { return errors.New("hook failed") }); err == nil {
		t.Fatal("expected rollback error")
	}
	after, _ := os.ReadFile(configPath)
	if string(after) != string(before) {
		t.Fatal("codex config mutated despite rollback")
	}
}
