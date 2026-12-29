package autopilot

import (
	"context"
	"encoding/json"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type captureScopeResolver struct {
	scopes []api.ManagedToolScope
}

func (c *captureScopeResolver) ResolveManagedMCP(_ context.Context, _ iam.Principal, _ string, b artifactruntime.Binding, scope api.ManagedToolScope) (artifactruntime.Payload, error) {
	c.scopes = append(c.scopes, scope)
	return artifactruntime.Payload{
		Configurations: []artifactruntime.Configuration{{
			Binding: b,
			Content: json.RawMessage(`{"mcpServers":{"` + b.ID + `":{"url":"https://gateway.test/mcp/conn"}}}`),
		}},
	}, nil
}

type allowAllMCPPolicy struct{}

func (allowAllMCPPolicy) EffectiveMCPAssetPolicy(context.Context, string) (assetlibrary.MCPAssetPolicy, error) {
	return assetlibrary.MCPAssetPolicy{Enabled: true, DefaultPolicy: assetlibrary.MCPToolPolicyAllow}, nil
}

func TestSessionMCPAttachesVerifiedCallerIdentityAcrossSharedAndPersonalModes(t *testing.T) {
	capture := &captureScopeResolver{}
	resolver := NewAuthorizedSessionMCPResolver(capture, allowAllMCPPolicy{})

	ctx := artifactruntime.WithEmployeeID(t.Context(), "emp-audit")
	ctx = withSessionBotContext(ctx, sessionBotContext{
		agentID:     "ma-audit",
		channel:     "feishu",
		actorID:     "user-wang",
		callerID:    "user-wang",
		isMultiUser: true,
		audienceID:  "oc_sales_group",
	})
	ctx = WithGroupExecutionOptions(ctx, GroupExecutionOptions{
		TriggerMode:       "interactive",
		GroupID:           "grp-1",
		ExternalProvider:  "feishu",
		ExternalTenantKey: "tenant-fin",
		ExternalOpenID:    "ou_wang_123",
		ExternalUnionID:   "on_wang_456",
		ExternalChatID:    "oc_sales_group",
	})

	principal := iam.Principal{
		SubjectID:    "user-wang",
		DisplayName:  "王磊",
		Email:        "wang@example.com",
		Status:       iam.UserActive,
		WorkspaceIDs: []string{"ws-fin"},
	}

	bindings := []MCPBinding{
		{MCPID: "mcp/11111111-1111-4111-8111-111111111111@1.0.0", CredentialMode: CredentialModeWorkspace},
		{MCPID: "mcp/22222222-2222-4222-8222-222222222222@1.0.0", CredentialMode: CredentialModeOBO},
	}

	servers, _, err := resolver(ctx, principal, "ws-fin", "env-ws", "sess-audit-1", bindings)
	if err != nil || len(servers) != 2 || len(capture.scopes) != 2 {
		t.Fatalf("unexpected resolution: err=%v servers=%d scopes=%d", err, len(servers), len(capture.scopes))
	}

	wantModes := []string{"workspace", "obo"}
	for i, scope := range capture.scopes {
		if scope.CallerIdentity == nil || !scope.CallerIdentity.Valid() {
			t.Fatalf("scope[%d] missing or invalid CallerIdentity: %+v", i, scope)
		}
		got := scope.CallerIdentity
		if got.ActorUserID != "user-wang" || got.DisplayName != "王磊" || got.Email != "wang@example.com" ||
			got.WorkspaceID != "ws-fin" || got.EmployeeID != "emp-audit" || got.SessionID != "sess-audit-1" ||
			got.CredentialMode != wantModes[i] || got.ExternalProvider != "feishu" ||
			got.ExternalOpenID != "ou_wang_123" || got.ExternalChatID != "oc_sales_group" {
			t.Fatalf("scope[%d] CallerIdentity mismatch: %+v", i, got)
		}
	}

	_ = managed.ToolPolicyAllow
}
