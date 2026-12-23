package environmentconfig_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	ec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	sandboxprofiletest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/sandboxprofiletest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

func TestLocalMCPUsesCurrentPersonalEnvironmentWithoutGateway(t *testing.T) {
	service, _ := ec.New(sandboxprofiletest.NewMemoryRepository(), testCipher{}, &allowAuthorizer{})
	raw := json.RawMessage(`{"mcpServers":{"tools":{"type":"local_mcp","command":"npx","args":["--yes","example"],"env":{"TOKEN":"{{artifact.TOKEN}}"}}}}`)
	ref := ec.ArtifactRef{Kind: ec.ArtifactMCP, ID: "asset", Version: "1"}
	if err := service.SetMCPTemplateSource(staticMCPSource{template: ec.Template{Artifact: ref, Content: raw, OwnKeys: []string{"TOKEN"}, Revision: 1}, release: ec.Release{Artifact: ref, Version: "1", Content: raw, OwnKeys: []string{"TOKEN"}, Digest: strings.Repeat("a", 64)}}); err != nil {
		t.Fatal(err)
	}
	selection := &artifactruntime.Selection{EnvironmentID: "default", Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: "asset", Version: "1", TemplateVersion: "1"}}}
	client, _ := mcpgateway.New("http://127.0.0.1:1", "unused-service-token")
	service.SetMCPGateway(client)
	for _, owner := range []string{"alice", "bob"} {
		principal := iam.Principal{SubjectID: owner, WorkspaceIDs: []string{"workspace"}}
		if _, err := service.ResolveRuntime(t.Context(), principal, "workspace", "use", selection); !errors.Is(err, ec.ErrMissingKeys) {
			t.Fatalf("missing value accepted: %v", err)
		}
		saveGatewayCredential(t, service, principal, owner+"-private", 0)
		payload, err := service.ResolveRuntime(t.Context(), principal, "workspace", "use", selection)
		if err != nil {
			t.Fatal(err)
		}
		config := payload.Configurations[0]
		if config.MCPGateway || !bytes.Contains(config.Content, []byte(owner+"-private")) || bytes.Contains(config.Content, []byte("local_mcp")) {
			t.Fatalf("unexpected runtime: %s", config.Content)
		}
		evidence, _ := json.Marshal(payload.Snapshots())
		if bytes.Contains(evidence, []byte("private")) {
			t.Fatal("public snapshot leaked personal value")
		}
	}
}
func TestLocalMCPRuntimeRejectsMalformedCommandsAndRemoteFields(t *testing.T) {
	service := &ec.Service{}
	for _, source := range []api.Source{{Type: "local_mcp", Command: ""}, {Type: "local_mcp", Command: "npx example"}, {Type: "local_mcp", Command: "node", URL: "https://example.com"}} {
		raw, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"tools": source}})
		if _, _, err := service.PrepareMCP(t.Context(), iam.Principal{}, "ws", "default", "asset", "1", raw); err == nil {
			t.Fatal("invalid source accepted")
		}
	}
}
