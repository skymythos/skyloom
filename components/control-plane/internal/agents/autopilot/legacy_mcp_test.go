package autopilot

import (
	"context"
	"errors"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	gatewayapi "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestLegacySnapshotMCPForcesOBOCheckForEnterpriseConnector(t *testing.T) {
	svc := &Service{
		ResolvePublishedCapability: func(_ context.Context, _ iam.Principal, _ string, ref automation.CapabilityRef) (assetlibrary.ResolvedCapability, error) {
			return assetlibrary.ResolvedCapability{
				Ref:    ref,
				Name:   "lark-mcp",
				Digest: "abc",
				MCP:    &assetlibrary.RemoteMCP{Source: gatewayapi.Source{Auth: gatewayapi.Authentication{Type: gatewayapi.AuthTypeEnterpriseConnector}}},
			}, nil
		},
		ResolveSessionMCP: func(_ context.Context, _, _, _, _ string, bindings []MCPBinding) ([]managed.MCPServerSpec, *managed.ToolPolicySet, error) {
			if len(bindings) != 1 || bindings[0].CredentialMode != CredentialModeOBO {
				t.Fatalf("expected legacy binding normalized to obo, got %#v", bindings)
			}
			return nil, nil, nil
		},
	}
	ver := ManagedAgentVersion{
		WorkspaceID: "ws-1",
		AgentID:     "ma-1",
		Version:     1,
		Snapshot: ManagedAgent{
			MCPBindings: []MCPBinding{{MCPID: "mcp/00000000-0000-4000-8000-000000000001@1.0.0", CredentialMode: CredentialModeWorkspace}},
		},
	}
	spec := &managed.RunSpec{Nodes: []managed.NodeSpec{{ID: "n1"}}}
	openGroup := WithGroupExecutionOptions(t.Context(), GroupExecutionOptions{GroupID: "g1", OpenExternalCaller: true})
	err := svc.applyLegacySessionMCP(openGroup, ver, "user-1", "sess-1", spec)
	if !errors.Is(err, ErrOBOAccountLinkRequired) {
		t.Fatalf("legacy enterprise_connector in open group = %v, want ErrOBOAccountLinkRequired", err)
	}
}
