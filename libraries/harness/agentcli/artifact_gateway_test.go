package agentcli_test

import (
	"encoding/json"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentcli"
	"github.com/pelletier/go-toml/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func gatewayArtifactPayload(endpoint string, trusted bool) artifactruntime.Payload {
	raw, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"tools": map[string]any{"url": endpoint, "headers": map[string]string{"Authorization": "Bearer gateway-lease"}}}})
	return artifactruntime.Payload{EnvironmentID: "dev", Configurations: []artifactruntime.Configuration{{Binding: artifactruntime.Binding{Kind: "mcp", ID: "asset", Version: "1", TemplateVersion: "1"}, SnapshotID: "snapshot", Digest: strings.Repeat("a", 64), Content: raw, MCPGateway: trusted}}}
}
func TestArtifactGatewayAllowsOnlyTrustedInternalHTTP(t *testing.T) {
	path := "/mcp/" + strings.Repeat("a", 64)
	for _, test := range []struct {
		url            string
		trusted, valid bool
	}{
		{"http://gateway.fusion.svc:8080" + path, false, false},
		{"http://gateway.fusion.svc:8080" + path, true, true},
		{"http://gateway.fusion.svc.cluster.local:8080" + path, true, true},
		{"http://localhost:8080" + path, true, true},
		{"http://127.0.0.1:8080" + path, true, true},
		{"http://[::1]:8080" + path, true, true},
		{"http://public.example.test" + path, true, false},
		{"http://gateway.fusion.svc:8080/wrong", true, false},
		{"http://gateway.fusion.svc:8080" + path + "?secret=x", true, false},
		{"http://gateway.fusion.svc:8080" + path + "?", true, false},
		{"http://user:pass@gateway.fusion.svc:8080" + path, true, false},
		{"http://gateway.fusion.svc:8080" + path + "#fragment", true, false},
		{"http://gateway.fusion.svc:8080/mcp/%61" + strings.Repeat("a", 63), true, false},
		{"https://public.example.test" + path, true, true},
		{"https://public.example.test/wrong", true, false},
		{"https://legacy.example.test/mcp", false, true},
	} {
		err := agentcli.ValidateArtifactConfiguration(gatewayArtifactPayload(test.url, test.trusted))
		if (err == nil) != test.valid {
			t.Fatalf("url=%s trusted=%v valid=%v err=%v", test.url, test.trusted, test.valid, err)
		}
	}
}
func TestArtifactGatewayMaterializesCodexAndClaudeLease(t *testing.T) {
	home := t.TempDir()
	codexHome, claudeHome := filepath.Join(home, "codex"), filepath.Join(home, "claude")
	for _, folder := range []string{codexHome, claudeHome} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte("model='test'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	endpoint := "http://gateway.fusion.svc:8080/mcp/" + strings.Repeat("b", 64)
	environment := map[string]string{"CODEX_HOME": codexHome, "CLAUDE_CONFIG_DIR": claudeHome}
	if err := agentcli.MaterializeArtifactConfiguration(home, gatewayArtifactPayload(endpoint, true), environment); err != nil {
		t.Fatal(err)
	}
	codexBytes, err := os.ReadFile(filepath.Join(codexHome, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	var codex struct {
		Servers map[string]struct {
			URL     string            `toml:"url"`
			Headers map[string]string `toml:"http_headers"`
		} `toml:"mcp_servers"`
	}
	if err := toml.Unmarshal(codexBytes, &codex); err != nil {
		t.Fatal(err)
	}
	if codex.Servers["tools"].URL != endpoint || codex.Servers["tools"].Headers["Authorization"] != "Bearer gateway-lease" {
		t.Fatalf("Codex=%v", codex)
	}
	claudeBytes, err := os.ReadFile(filepath.Join(claudeHome, ".claude.json"))
	if err != nil {
		t.Fatal(err)
	}
	var claude struct {
		Servers map[string]struct {
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(claudeBytes, &claude); err != nil {
		t.Fatal(err)
	}
	if claude.Servers["tools"].URL != endpoint || claude.Servers["tools"].Headers["Authorization"] != "Bearer gateway-lease" {
		t.Fatalf("Claude=%v", claude)
	}
}
