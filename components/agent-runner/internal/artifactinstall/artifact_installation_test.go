package artifactinstall

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentcli"
)

func TestArtifactInstallationHandlerInstallsCumulativelyAndIsIdempotent(t *testing.T) {
	home := t.TempDir()
	plan := agentcli.Plan{Version: agentcli.SchemaV1, Entries: []agentcli.Entry{
		{CLI: "codex", Generation: "g1", ModelID: "model", BaseURL: "https://gateway.example/v1", Protocol: agentcli.ProtocolOpenAIResponses, APIKeyEnv: agentcli.APIKeyEnvFor("codex")},
		{CLI: "claude", Generation: "g1", ModelID: "model", BaseURL: "https://gateway.example/v1", Protocol: agentcli.ProtocolAnthropicMessages, APIKeyEnv: agentcli.APIKeyEnvFor("claude")},
	}}
	environment, err := agentcli.Materialize(home, plan, agentcli.DefaultRegistry())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", environment["CODEX_HOME"])
	t.Setenv("CLAUDE_CONFIG_DIR", environment["CLAUDE_CONFIG_DIR"])
	handler := NewArtifactInstallationHandler(home, "user-1")
	for _, value := range []struct{ operation, name string }{{"operation-1", "jira"}, {"operation-2", "github"}} {
		response := installArtifact(t, handler, value.operation, value.name, "user-1")
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"status":"installed"`) {
			t.Fatalf("install %s = %d %s", value.name, response.Code, response.Body.String())
		}
	}
	config, err := os.ReadFile(filepath.Join(environment["CODEX_HOME"], "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(config, []byte(`[mcp_servers."jira"]`)) || !bytes.Contains(config, []byte(`[mcp_servers."github"]`)) {
		t.Fatalf("Codex MCP config lost an installation: %s", config)
	}
	claude, err := os.ReadFile(filepath.Join(environment["CLAUDE_CONFIG_DIR"], ".claude.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(claude, []byte(`"jira"`)) || !bytes.Contains(claude, []byte(`"github"`)) {
		t.Fatalf("Claude MCP config lost an installation: %s", claude)
	}
	if _, err := agentcli.Materialize(home, plan, agentcli.DefaultRegistry()); err != nil {
		t.Fatal(err)
	}
	bootstrapContent, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"jira": map[string]any{"url": "https://jira.example/mcp", "headers": map[string]string{"Authorization": "bootstrap-secret"}}}})
	bootstrapPayload := artifactruntime.Payload{EnvironmentID: "env-1", Configurations: []artifactruntime.Configuration{{Binding: artifactruntime.Binding{Kind: "mcp", ID: "public/jira", Version: "1.0.0", TemplateVersion: "1"}, SnapshotID: "snapshot-jira", Digest: strings.Repeat("a", 64), Content: bootstrapContent}}}
	if err := agentcli.MaterializeArtifactConfiguration(home, bootstrapPayload, environment); err != nil {
		t.Fatal(err)
	}
	config, _ = os.ReadFile(filepath.Join(environment["CODEX_HOME"], "config.toml"))
	claude, _ = os.ReadFile(filepath.Join(environment["CLAUDE_CONFIG_DIR"], ".claude.json"))
	if !bytes.Contains(config, []byte(`[mcp_servers.jira]`)) || !bytes.Contains(config, []byte(`[mcp_servers.github]`)) || !bytes.Contains(config, []byte(`model = 'model'`)) {
		t.Fatalf("Codex restart lost model or MCP config: %s", config)
	}
	if !bytes.Contains(claude, []byte(`"jira"`)) || !bytes.Contains(claude, []byte(`"github"`)) {
		t.Fatalf("Claude restart lost MCP config: %s", claude)
	}
	if response := installArtifact(t, handler, "operation-1", "jira", "user-1"); response.Code != http.StatusOK {
		t.Fatalf("idempotent retry = %d %s", response.Code, response.Body.String())
	}
	if response := installArtifact(t, handler, "operation-1", "different", "user-1"); response.Code != http.StatusConflict {
		t.Fatalf("operation conflict = %d", response.Code)
	}
	if response := installArtifact(t, handler, "operation-3", "private", "user-2"); response.Code != http.StatusForbidden {
		t.Fatalf("owner rejection = %d", response.Code)
	}
	ledger, err := os.ReadFile(filepath.Join(home, ".fusion", "artifact-installations.json"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(ledger, []byte("secret-jira")) || bytes.Contains(ledger, []byte("secret-github")) {
		t.Fatal("ledger persisted artifact secrets")
	}
	if info, err := os.Stat(filepath.Join(home, ".fusion", "artifact-installations.json")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("ledger mode = %v, %v", info.Mode(), err)
	}
}

func TestArtifactInstallationHandlerReconcilesAllCLIsAndChecksRevision(t *testing.T) {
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
	for _, key := range []string{"CODEX_HOME", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR", "DSH_HOME", "QWEN_HOME"} {
		t.Setenv(key, env[key])
	}
	handler := NewArtifactInstallationHandler(home, "user-1")
	d1 := strings.Repeat("a", 64)
	body, _ := json.Marshal(artifactruntime.ReconcileRequest{
		Revision:      2,
		DesiredDigest: d1,
		Payload: artifactruntime.Payload{
			EnvironmentID: artifactruntime.DefaultEnvironmentID,
			Configurations: []artifactruntime.Configuration{{
				Name:       "docs-mcp",
				Binding:    artifactruntime.Binding{Kind: "mcp", ID: "mcp-docs", Version: "1.0.0", TemplateVersion: "1.0.0"},
				SnapshotID: "snap-1",
				Digest:     d1,
				Content:    json.RawMessage(`{"mcpServers":{"default":{"url":"https://docs.example/mcp"}}}`),
			}},
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/internal/v1/artifact-installations/reconcile", bytes.NewReader(body))
	req.Header.Set("X-Forwarded-User", "user-1")
	req.Header.Set("X-Fusion-Runtime-Generation", "1")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"status":"installed"`) {
		t.Fatalf("reconcile=%d %s", rec.Code, rec.Body.String())
	}
	statusReq := httptest.NewRequest(http.MethodGet, "/internal/v1/artifact-installations/reconcile-status", nil)
	statusReq.Header.Set("X-Forwarded-User", "user-1")
	statusReq.Header.Set("X-Fusion-Runtime-Generation", "1")
	statusRec := httptest.NewRecorder()
	handler.ServeHTTP(statusRec, statusReq)
	if statusRec.Code != http.StatusOK || !strings.Contains(statusRec.Body.String(), `"revision":2`) {
		t.Fatalf("reconcile status=%d %s", statusRec.Code, statusRec.Body.String())
	}
	staleBody, _ := json.Marshal(artifactruntime.ReconcileRequest{
		Revision:      1,
		DesiredDigest: d1,
		Payload:       artifactruntime.Payload{EnvironmentID: artifactruntime.DefaultEnvironmentID},
	})
	staleReq := httptest.NewRequest(http.MethodPost, "/internal/v1/artifact-installations/reconcile", bytes.NewReader(staleBody))
	staleReq.Header.Set("X-Forwarded-User", "user-1")
	staleReq.Header.Set("X-Fusion-Runtime-Generation", "1")
	staleRec := httptest.NewRecorder()
	handler.ServeHTTP(staleRec, staleReq)
	if staleRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 for stale revision, got %d %s", staleRec.Code, staleRec.Body.String())
	}
}

func installArtifact(t *testing.T, handler http.Handler, operationID, name, owner string) *httptest.ResponseRecorder {
	t.Helper()
	content, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{name: map[string]any{"url": "https://" + name + ".example/mcp", "headers": map[string]string{"Authorization": "secret-" + name}}}})
	payload := artifactruntime.Payload{EnvironmentID: "env-1", Configurations: []artifactruntime.Configuration{{Binding: artifactruntime.Binding{Kind: "mcp", ID: "public/" + name, Version: "1.0.0", TemplateVersion: "1"}, SnapshotID: "snapshot-" + name, Digest: strings.Repeat("a", 64), Content: content}}}
	body, _ := json.Marshal(artifactruntime.InstallationRequest{OperationID: operationID, Payload: payload})
	request := httptest.NewRequest(http.MethodPost, "/internal/v1/artifact-installations/install", bytes.NewReader(body))
	request.Header.Set("X-Forwarded-User", owner)
	request.Header.Set("X-Fusion-Runtime-Generation", "1")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}
