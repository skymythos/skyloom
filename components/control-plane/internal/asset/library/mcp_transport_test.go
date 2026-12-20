package assetlibrary_test

import (
	"encoding/json"
	"errors"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

func TestMCPTransportPublicationValidation(t *testing.T) {
	for _, kind := range []string{"", "remote_mcp", "openapi"} {
		for _, mode := range []string{"", "auto", "streamable-http", "sse", "websocket", "SSE", " sse", "{{artifact.TRANSPORT}}"} {
			t.Run(kind+"/"+mode, func(t *testing.T) {
				source := api.Source{Type: kind, URL: "https://tools.example.test", Transport: mode}
				if kind == "openapi" {
					source.Document = "openapi: 3.1.0\npaths: {}"
				}
				raw, err := json.Marshal(assetlibrary.MCPContent{MCPServers: map[string]assetlibrary.MCPRemoteServer{"tools": source}})
				if err != nil {
					t.Fatal(err)
				}
				valid := mode == "" || kind != "openapi" && (mode == "auto" || mode == "streamable-http" || mode == "sse")
				err = assetlibrary.ValidateMCPContent(raw, mcpendpoint.Policy{})
				if valid && err != nil {
					t.Fatal(err)
				}
				if !valid && !errors.Is(err, assetlibrary.ErrInvalid) {
					t.Fatalf("accepted transport: %s", raw)
				}
			})
		}
	}
}

func TestMCPTransportPreservesArtifactReferences(t *testing.T) {
	raw := json.RawMessage(`{"mcpServers":{"tools":{"url":"https://tools.example.test","transport":"sse","headers":{"Authorization":"Bearer {{artifact.TOKEN}}"}}}}`)
	keys, err := assetlibrary.MCPArtifactKeys(raw)
	if err != nil || len(keys) != 1 || keys[0] != "TOKEN" {
		t.Fatalf("keys=%v err=%v", keys, err)
	}
	var content assetlibrary.MCPContent
	if err := json.Unmarshal(raw, &content); err != nil {
		t.Fatal(err)
	}
	if content.MCPServers["tools"].Transport != "sse" {
		t.Fatalf("transport lost: %+v", content)
	}
}
