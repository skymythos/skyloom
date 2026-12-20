package load

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMCPOverlay_UsesDeclaredServerProtocol(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "..", "schema")
	meta, _, err := ReadMetaUnstable(dir)
	if err != nil {
		t.Fatal(err)
	}
	schema, _, err := ReadSchemaUnstable(dir)
	if err != nil {
		t.Fatal(err)
	}
	originalPrompt := schema.Defs["PromptRequest"]
	if err := ApplyMCPOverlay(dir, meta, schema); err != nil {
		t.Fatal(err)
	}
	if schema.Defs["MessageMcpRequest"].XSide != "client" || schema.Defs["MessageMcpNotification"].XSide != "agent" {
		t.Fatal("MCP request/notification directions differ from official snapshot")
	}
	if schema.Defs["ConnectMcpRequest"] != nil || schema.Defs["MessageMcpRequest"].Properties["connectionId"] != nil {
		t.Fatal("legacy MCP protocol remains active")
	}
	if schema.Defs["MessageMcpRequest"].Properties["serverId"] == nil || schema.Defs["McpServerAcp"] == nil {
		t.Fatal("declared server protocol is incomplete")
	}
	if schema.Defs["PromptRequest"] != originalPrompt || meta.AgentMethods["session_prompt"] != "session/prompt" {
		t.Fatal("MCP overlay changed unrelated session protocol")
	}
	if err := ApplyMCPOverlay(dir, meta, schema); err != nil {
		t.Fatal("overlay is not repeatable:", err)
	}
}

func TestMCPOverlay_RejectsIncompleteSnapshots(t *testing.T) {
	dir := t.TempDir()
	if err := ApplyMCPOverlay(dir, nil, nil); err != nil {
		t.Fatal("absent optional overlay should be ignored:", err)
	}
	experimental := filepath.Join(dir, "experimental")
	if err := os.Mkdir(experimental, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(experimental, "schema.unstable.json"), []byte(`{"$defs":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ApplyMCPOverlay(dir, &Meta{}, &Schema{}); err == nil {
		t.Fatal("accepted schema without metadata")
	}
	if _, err := selectMCPDefinitions(&Schema{}); err == nil {
		t.Fatal("accepted missing MCP root definitions")
	}
}
