package remotetask

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestRestoreUsesFrozenCapabilitiesInsteadOfReplanning(t *testing.T) {
	manager, provider, _, _, _ := newRestoreTestManager(t)
	frozen := manager.records["task-restore"].CapabilityLock
	manager.resolveCapabilities = func(context.Context, CreateRequest, string) (CapabilityResolution, error) {
		t.Error("restore re-resolved floating Flow references")
		changed := frozen
		changed.Skills = append([]sandbox.SkillBundleLock(nil), frozen.Skills...)
		changed.Skills[0].Version = "2.0.0"
		return CapabilityResolution{Lock: changed, DownloadToken: "latest-token"}, nil
	}
	refreshed := false
	manager.refreshCapabilities = func(_ context.Context, _ CreateRequest, _ string, lock sandbox.CapabilityLock) (CapabilityResolution, error) {
		refreshed = true
		if !reflect.DeepEqual(lock, frozen) {
			t.Fatal("restore did not renew the frozen capability lock")
		}
		return CapabilityResolution{Lock: lock, DownloadToken: "renewed-token"}, nil
	}
	_, err := manager.RestoreRuntime(t.Context(), RestoreTaskRequest{WorkspaceID: "workspace-1", TaskID: "task-restore", SnapshotID: "snapshot-ready", RequestedByUserID: "operator-1", IdempotencyKey: "frozen-restore"})
	if err != nil || !refreshed || !reflect.DeepEqual(provider.created.Bootstrap.Capabilities, frozen) {
		t.Fatal("restore changed its frozen capabilities", err)
	}
}

func TestRestoreMarketGatewayKeepsAddressAndRenewsLease(t *testing.T) {
	manager, provider, coordinator, _, _ := newRestoreTestManager(t)
	record := manager.records["task-restore"]
	const asset = "0c117b34-2560-4cb3-a6ef-636a74829775"
	origin := "https://gateway.example"
	t.Setenv("FUSION_MCP_GATEWAY_URL", origin)
	t.Setenv("FUSION_MCP_GATEWAY_TOKEN", "management-token")
	binding := artifactruntime.Binding{Kind: "mcp", ID: asset, Version: "1.0.0", TemplateVersion: "1.0.0"}
	content, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"tickets": map[string]any{"url": origin + "/mcp/" + strings.Repeat("a", 64), "headers": map[string]string{"Authorization": "Bearer renewed-lease"}}}})
	payload := artifactruntime.Payload{EnvironmentID: "default", Configurations: []artifactruntime.Configuration{{Binding: binding, SnapshotID: "snapshot", Digest: strings.Repeat("b", 64), MCPGateway: true, Content: content}}}
	pending := CapabilityResolution{Lock: sandbox.CapabilityLock{Version: sandbox.CapabilityLockVersion, RemoteMCP: []sandbox.RemoteMCPLock{{ID: asset, ServerName: "tickets", Version: "1.0.0", MCPGateway: true, Transport: "streamable-http", ProxyPort: 18100, EndpointPath: "/mcp", HealthPath: "/healthz", Required: true}}, StageProfiles: []sandbox.StageCapabilityProfile{{WorkNodeID: "understand", MCP: []string{asset}}}}}
	frozen := pending
	if err := applyArtifactMCPConfiguration(payload, &frozen); err != nil {
		t.Fatal(err)
	}
	record.CapabilityLock, record.Request.ArtifactConfigurationSnapshots = frozen.Lock, payload.Snapshots()
	record.Request.ArtifactConfiguration = &artifactruntime.Selection{EnvironmentID: "default", Artifacts: []artifactruntime.Binding{binding}}
	record.Restore = &persistedRestore{State: RestorePreparing, TargetRuntimeGeneration: 2}
	manager.resolveArtifactConfiguration = func(context.Context, CreateRequest, string, artifactruntime.Selection) (artifactruntime.Payload, error) {
		return payload, nil
	}
	manager.resolveCapabilities = func(context.Context, CreateRequest, string) (CapabilityResolution, error) {
		lock := pending.Lock
		lock.RemoteMCP = append([]sandbox.RemoteMCPLock(nil), lock.RemoteMCP...)
		lock.RemoteMCP[0].URL = ""
		return CapabilityResolution{Lock: lock}, nil
	}
	manager.refreshCapabilities = func(_ context.Context, _ CreateRequest, _ string, lock sandbox.CapabilityLock) (CapabilityResolution, error) {
		return CapabilityResolution{Lock: lock}, nil
	}
	_, _, restored, err := manager.prepareRestoredRuntime(t.Context(), record, coordinator.verifyResult, 2)
	if err != nil || !reflect.DeepEqual(restored.CapabilityLock, record.CapabilityLock) {
		t.Fatal("market MCP could not restore its frozen Gateway address", err)
	}
	if provider.material["mcp:"+asset][artifactMCPSecretEnvironment(asset, "Authorization")] != "Bearer renewed-lease" {
		t.Fatal("restore lost the renewed Gateway lease")
	}
}
