package assetlibrary_test

import (
	"encoding/json"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"reflect"
	"testing"
)

func TestLocalMCPDefinitionIsStaticAndSecretsAreReferences(t *testing.T) {
	source := api.Source{Type: "local_mcp", Command: "npx", Args: []string{"--yes", "@scope/server"}, Env: map[string]string{"TOKEN": "{{artifact.PERSONAL_TOKEN}}"}}
	raw := localDefinition(t, source)
	if _, _, err := assetlibrary.NormalizeContent(assetlibrary.KindMCP, raw, mcpendpoint.Policy{}); err != nil {
		t.Fatal(err)
	}
	keys, err := assetlibrary.MCPArtifactKeys(raw)
	if err != nil || !reflect.DeepEqual(keys, []string{"PERSONAL_TOKEN"}) {
		t.Fatal(keys, err)
	}
	remote, err := assetlibrary.ParseRemoteMCP(raw)
	if err != nil || remote.Source.Command != "npx" {
		t.Fatal(remote, err)
	}
	for name, change := range map[string]func(*api.Source){
		"remote URL": func(s *api.Source) { s.URL = "https://example.com" }, "headers": func(s *api.Source) { s.Headers = map[string]string{"X": "value"} }, "OAuth": func(s *api.Source) { s.Auth.Type = "oauth" }, "transport": func(s *api.Source) { s.Transport = "stdio" }, "document": func(s *api.Source) { s.Document = "openapi: 3.1.0" }, "plaintext": func(s *api.Source) { s.Env = map[string]string{"TOKEN": "personal-secret"} }, "partial reference": func(s *api.Source) { s.Env = map[string]string{"TOKEN": "Bearer {{artifact.TOKEN}}"} }, "platform reference": func(s *api.Source) { s.Env = map[string]string{"TOKEN": "{{platform.TOKEN}}"} }, "invalid key": func(s *api.Source) { s.Env = map[string]string{"BAD-KEY": "{{artifact.TOKEN}}"} }, "command template": func(s *api.Source) { s.Command = "{{artifact.COMMAND}}" }, "argument template": func(s *api.Source) { s.Args = []string{"{{artifact.TOKEN}}"} }, "inline argv": func(s *api.Source) { s.Command = "npx example" }, "tools": func(s *api.Source) { s.AllowedTools = []string{} }} {
		t.Run(name, func(t *testing.T) {
			copy := source
			change(&copy)
			if assetlibrary.ValidateMCPContent(localDefinition(t, copy), mcpendpoint.Policy{}) == nil {
				t.Fatal("invalid definition accepted")
			}
		})
	}
	source.Type = "remote_mcp"
	source.URL = "https://example.com"
	if assetlibrary.ValidateMCPContent(localDefinition(t, source), mcpendpoint.Policy{}) == nil {
		t.Fatal("remote command accepted")
	}
}
func localDefinition(t *testing.T, source api.Source) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"mcpServers": map[string]any{"tools": source}})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
