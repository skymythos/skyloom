package autopilot

import (
	"context"
	"errors"
	"testing"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	gatewayapi "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestLegacySnapshotMCPNormalizesEnterpriseConnectorToBotAndOAuthToOBO(t *testing.T) {
	store := NewMemoryStore()
	var seenMode CredentialMode
	svc := &Service{
		Store: store,
		ResolvePublishedCapability: func(_ context.Context, _ iam.Principal, _ string, ref automation.CapabilityRef) (assetlibrary.ResolvedCapability, error) {
			return assetlibrary.ResolvedCapability{
				Ref:    ref,
				Name:   "lark-mcp",
				Digest: "abc",
				MCP:    &assetlibrary.RemoteMCP{Source: gatewayapi.Source{Auth: gatewayapi.Authentication{Type: gatewayapi.AuthTypeEnterpriseConnector}}},
			}, nil
		},
		ResolveSessionMCP: func(_ context.Context, _, _, _, _ string, bindings []MCPBinding) ([]managed.MCPServerSpec, *managed.ToolPolicySet, error) {
			seenMode = bindings[0].CredentialMode
			return nil, nil, nil
		},
	}
	ver := ManagedAgentVersion{
		WorkspaceID: "ws-1",
		AgentID:     "ma-1",
		Version:     1,
		Snapshot: ManagedAgent{
			ID:          "ma-1",
			WorkspaceID: "ws-1",
			Name:        "Agent",
			MCPBindings: []MCPBinding{{MCPID: "mcp/00000000-0000-4000-8000-000000000001@1.0.0", CredentialMode: CredentialModeOBO}},
		},
	}
	spec := &managed.RunSpec{Nodes: []managed.NodeSpec{{ID: "n1"}}}
	openGroup := withSessionBotContext(
		WithGroupExecutionOptions(t.Context(), GroupExecutionOptions{GroupID: "g1", OpenExternalCaller: true}),
		sessionBotContext{agentID: "ma-1", channel: "feishu", actorID: "im_member:1", isMultiUser: true, audienceID: "oc_1"},
	)
	if err := svc.applyLegacySessionMCP(openGroup, ver, "im_member:1", "sess-1", spec); !errors.Is(err, ErrBotIMBindingRequired) {
		t.Fatalf("legacy enterprise_connector without bot binding = %v, want ErrBotIMBindingRequired", err)
	}

	now := time.Now().UTC()
	if _, err := store.SaveAgent(t.Context(), ver.Snapshot, 0); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.upsertIMBindingTx(t.Context(), "ws-1", "ma-1", IMConnection{
		ID: "aim-1", WorkspaceID: "ws-1", AgentID: "ma-1", Provider: "feishu", ProviderFamily: "lark",
		AppID: "cli_1", ExternalScope: "cli_1", ExternalBotID: "ou_1", Enabled: true, Revision: 1,
	}, IMChannelBinding{ConnectionID: "aim-1", Provider: "feishu", Enabled: true}, "u-1", now); err != nil {
		t.Fatal(err)
	}
	if err := svc.applyLegacySessionMCP(openGroup, ver, "im_member:1", "sess-1", spec); err != nil {
		t.Fatalf("legacy enterprise_connector with bot binding in open group = %v, want nil", err)
	}
	if seenMode != CredentialModeBot {
		t.Fatalf("expected legacy enterprise_connector normalized to bot, got %q", seenMode)
	}

	svc.ResolvePublishedCapability = func(_ context.Context, _ iam.Principal, _ string, ref automation.CapabilityRef) (assetlibrary.ResolvedCapability, error) {
		return assetlibrary.ResolvedCapability{
			Ref:    ref,
			Name:   "oauth-mcp",
			Digest: "def",
			MCP:    &assetlibrary.RemoteMCP{Source: gatewayapi.Source{Auth: gatewayapi.Authentication{Type: "oauth"}}},
		}, nil
	}
	ver.Snapshot.MCPBindings = []MCPBinding{{MCPID: "mcp/00000000-0000-4000-8000-000000000002@1.0.0", CredentialMode: CredentialModeWorkspace}}
	if err := svc.applyLegacySessionMCP(openGroup, ver, "im_member:1", "sess-2", spec); !errors.Is(err, ErrOBOAccountLinkRequired) {
		t.Fatalf("legacy oauth in open group = %v, want ErrOBOAccountLinkRequired", err)
	}
}
