package cowork

import (
	"context"
	"errors"
	"strings"
	"testing"

	agents "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestPublishedAgentsResolveProjectsWorkspaceMCPAndPolicies(t *testing.T) {
	t.Parallel()
	const assetID = "0549f699-d51f-46a1-a1c3-478614d8dcf8"
	mcpRef := "mcp/" + assetID + "@1.0.0"
	digest := strings.Repeat("a", 64)
	p := iam.Principal{
		SubjectID:    "owner",
		Status:       iam.UserActive,
		WorkspaceIDs: []string{"ws"},
		Memberships:  []iam.Membership{{WorkspaceID: "ws", Role: iam.WorkspaceMember}},
	}
	ctx := iam.WithPrincipal(t.Context(), p)
	svc := &autopilot.Service{
		Store: autopilot.NewMemoryStore(),
		ResolvePublishedModel: func(context.Context, string, string) (string, managed.ModelSpec, error) {
			return "claude", managed.ModelSpec{Protocol: "anthropic-messages", ModelID: "claude-sonnet"}, nil
		},
		ResolveEnvironmentImage: func(context.Context, string, string) (string, string, error) {
			return "", "", nil
		},
		GetPublishedAsset: func(context.Context, iam.Principal, string) (assetlibrary.Asset, error) {
			return assetlibrary.Asset{LatestVersion: "1.0.0"}, nil
		},
		GetPublishedMCPPolicy: func(context.Context, string) (assetlibrary.MCPAssetPolicy, error) {
			return assetlibrary.MCPAssetPolicy{Enabled: true}, nil
		},
		ResolvePublishedCapability: func(context.Context, iam.Principal, string, automation.CapabilityRef) (assetlibrary.ResolvedCapability, error) {
			return assetlibrary.ResolvedCapability{Name: "docs", Digest: digest, MCP: &assetlibrary.RemoteMCP{Name: "docs"}}, nil
		},
		ResolveAuthorizedSessionMCP: func(context.Context, iam.Principal, string, string, string, []autopilot.MCPBinding) ([]managed.MCPServerSpec, *managed.ToolPolicySet, error) {
			return []managed.MCPServerSpec{{Name: "docs", URL: "https://docs.example", Type: "http"}}, nil, nil
		},
	}

	draft, err := svc.SaveAgent(ctx, p, autopilot.ManagedAgent{
		WorkspaceID:   "ws",
		Name:          "Workspace MCP Agent",
		Instructions:  "Use workspace MCP",
		SourceMode:    autopilot.SourceModeDirect,
		Model:         "gw::model",
		EnvironmentID: "env-ws",
		MCPBindings: []autopilot.MCPBinding{{
			MCPID:          mcpRef,
			CredentialMode: autopilot.CredentialModeWorkspace,
			ToolPolicies:   map[string]managed.ToolPolicy{"search": managed.ToolPolicyAllow, "delete": managed.ToolPolicyDeny},
		}},
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := svc.PreviewAgentRelease(ctx, p, "ws", draft.ID)
	if err != nil || !preview.AutomationAvailable {
		t.Fatalf("preview = %+v, err=%v", preview, err)
	}
	ver, err := svc.PublishAgentRelease(ctx, p, "ws", draft.ID, autopilot.PublishInput{
		IdempotencyKey: "pub-1", PreviewDigest: preview.PreviewDigest, ExpectedDraftRevision: preview.DraftRevision,
	})
	if err != nil {
		t.Fatal(err)
	}

	adapter := PublishedAgents{Service: svc}
	spec, err := adapter.Resolve(ctx, p, "ws", draft.ID, uint64(ver.Version), true)
	if err != nil {
		t.Fatalf("Resolve err = %v", err)
	}
	if !spec.RequireEnvironment || spec.EnvironmentID != "env-ws" {
		t.Fatalf("RequireEnvironment/EnvironmentID = %v / %q", spec.RequireEnvironment, spec.EnvironmentID)
	}
	if len(spec.Capabilities) != 1 || spec.Capabilities[0].Kind != automation.CapabilityMCP || spec.Capabilities[0].Ref != mcpRef || spec.Capabilities[0].SHA256 != digest {
		t.Fatalf("Capabilities = %+v", spec.Capabilities)
	}
	if got := spec.MCPToolPolicies[mcpRef]; got["search"] != "allow" || got["delete"] != "deny" {
		t.Fatalf("MCPToolPolicies = %+v", spec.MCPToolPolicies)
	}

	// OBO MCP remains rejected for Automation bindings.
	oboDraft, err := svc.SaveAgent(ctx, p, autopilot.ManagedAgent{
		WorkspaceID:  "ws",
		Name:         "OBO MCP Agent",
		Instructions: "Use OBO MCP",
		SourceMode:   autopilot.SourceModeDirect,
		Model:        "gw::model",
		MCPBindings: []autopilot.MCPBinding{{
			MCPID:          mcpRef,
			CredentialMode: autopilot.CredentialModeOBO,
		}},
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	oboPreview, err := svc.PreviewAgentRelease(ctx, p, "ws", oboDraft.ID)
	if err != nil || oboPreview.AutomationAvailable || !oboPreview.InteractionAvailable {
		t.Fatalf("oboPreview = %+v, err=%v", oboPreview, err)
	}
	oboVer, err := svc.PublishAgentRelease(ctx, p, "ws", oboDraft.ID, autopilot.PublishInput{
		IdempotencyKey: "pub-obo", PreviewDigest: oboPreview.PreviewDigest, ExpectedDraftRevision: oboPreview.DraftRevision,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.Resolve(ctx, p, "ws", oboDraft.ID, uint64(oboVer.Version), true); !errors.Is(err, agents.ErrConflict) {
		t.Fatalf("OBO Resolve err = %v, want ErrConflict", err)
	}
}
