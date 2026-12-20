package capabilityprovisioner

import (
	"encoding/json"
	"errors"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"strings"
	"testing"
)

func TestMarketplaceStdioMCPFreezesDefinitionAndStageAuthorization(t *testing.T) {
	p, source, request := marketplaceFixture(t)
	p.gatewayURL = ""
	source.asset.MCP.Source = api.Source{Type: "local_mcp", Command: "npx", Args: []string{"--yes", "server"}, Env: map[string]string{"TOKEN": "{{artifact.TOKEN}}"}}
	result, err := p.Prepare(t.Context(), platformAdmin(), request)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Lock.StdioMCP) != 1 || len(result.Lock.RemoteMCP) != 0 || result.Lock.StdioMCP[0].Command != "npx" || len(result.Lock.StageProfiles[1].MCP) != 0 {
		t.Fatalf("wrong frozen lock: %+v", result.Lock)
	}
	serialized, _ := json.Marshal(result.Lock)
	if strings.Contains(string(serialized), "artifact.TOKEN") {
		t.Fatal("env template leaked into lock")
	}
	if _, err = p.PrepareFrozen(t.Context(), platformAdmin(), request.WorkspaceID, request.TaskID, result.Lock); err != nil {
		t.Fatal(err)
	}
	result.Lock.StdioMCP[0].Command = "other"
	if _, err = p.PrepareFrozen(t.Context(), platformAdmin(), request.WorkspaceID, request.TaskID, result.Lock); !errors.Is(err, ErrCapabilityDigest) {
		t.Fatal("changed command accepted", err)
	}
	result.Lock.StdioMCP[0].Command = "npx"
	source.asset.Digest = strings.Repeat("b", 64)
	if _, err = p.PrepareFrozen(t.Context(), platformAdmin(), request.WorkspaceID, request.TaskID, result.Lock); !errors.Is(err, ErrCapabilityDigest) {
		t.Fatal("changed release accepted", err)
	}
}
func TestResolvedStdioMCPKeepsSecretsOutsideLock(t *testing.T) {
	p, source, _ := marketplaceFixture(t)
	source.asset.Ref.AssetID = marketplaceMCPID
	source.asset.Ref.Version = "1.0.0"
	source.asset.MCP.Source = api.Source{Type: "local_mcp", Command: "node", Args: []string{"server.js"}, Env: map[string]string{"TOKEN": "{{artifact.TOKEN}}"}}
	lock := marketplaceStdioLock(source.asset)
	asset := ResolvedAsset{Kind: "mcp", ID: lock.ID, Name: lock.ServerName, Version: lock.Version, Digest: source.asset.Digest, Stdio: &lock, StdioEnv: map[string]string{"TOKEN": "private-value"}, Required: true}
	result, err := p.PrepareResolved("task", "work", Result{}, []ResolvedAsset{asset})
	if err != nil {
		t.Fatal(err)
	}
	if string(result.MCPSecrets[lock.ID]["TOKEN"]) != "private-value" || len(result.Lock.StdioMCP) != 1 {
		t.Fatal("secret not passed privately")
	}
	raw, _ := json.Marshal(result.Lock)
	if strings.Contains(string(raw), "private-value") {
		t.Fatal("secret persisted in lock")
	}
	asset.StdioEnv = map[string]string{"EXTRA": "private"}
	if _, err = p.PrepareResolved("task", "work", Result{}, []ResolvedAsset{asset}); err == nil {
		t.Fatal("undeclared key accepted")
	}
	asset.StdioEnv = map[string]string{"TOKEN": "private"}
	asset.Digest = strings.Repeat("b", 64)
	if _, err = p.PrepareResolved("task", "work", Result{Lock: sandbox.CapabilityLock{}}, []ResolvedAsset{asset}); err == nil {
		t.Fatal("identity replacement accepted")
	}
}
