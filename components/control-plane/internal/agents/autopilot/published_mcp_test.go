package autopilot_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	gatewayapi "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

func TestPublishedWorkspaceMCPAllowsAutomationAndVerifiesLocks(t *testing.T) {
	const assetID = "0549f699-d51f-46a1-a1c3-478614d8dcf8"
	p := memberPrincipal("owner", "ws", iam.WorkspaceMember)
	ctx := iam.WithPrincipal(t.Context(), p)
	current := "1.2.3"
	policyEnabled := true
	orch := newFakeOrch()
	s := &autopilot.Service{
		Store: autopilot.NewMemoryStore(), Orch: orch, ResolvePublishedModel: testPublicationModel,
		ResolveEnvironmentImage: func(context.Context, string, string) (string, string, error) {
			return "", "", nil
		},
		GetPublishedAsset: func(context.Context, iam.Principal, string) (assetlibrary.Asset, error) {
			return assetlibrary.Asset{LatestVersion: current}, nil
		},
		GetPublishedMCPPolicy: func(context.Context, string) (assetlibrary.MCPAssetPolicy, error) {
			return assetlibrary.MCPAssetPolicy{Enabled: policyEnabled}, nil
		},
		ResolvePublishedCapability: func(_ context.Context, principal iam.Principal, workspace string, ref automation.CapabilityRef) (assetlibrary.ResolvedCapability, error) {
			if principal.SubjectID != p.SubjectID || workspace != "ws" || ref.Version != "1.2.3" {
				return assetlibrary.ResolvedCapability{}, assetlibrary.ErrForbidden
			}
			return assetlibrary.ResolvedCapability{Name: "docs", Digest: strings.Repeat("a", 64), MCP: &assetlibrary.RemoteMCP{Name: "docs"}}, nil
		},
		ResolveAuthorizedSessionMCP: func(_ context.Context, p iam.Principal, workspace, environment, session string, bindings []autopilot.MCPBinding) ([]managed.MCPServerSpec, *managed.ToolPolicySet, error) {
			if workspace != "ws" || environment != "env" || len(bindings) != 1 || bindings[0].MCPID != "mcp/"+assetID+"@1.2.3" {
				return nil, nil, autopilot.ErrInvalid
			}
			return []managed.MCPServerSpec{{Name: "docs", URL: "https://docs.example", Type: "http"}}, nil, nil
		},
	}
	draft := validAgent("ws")
	draft.Model, draft.EnvironmentID = "gw::model", "env"
	draft.MCPBindings = []autopilot.MCPBinding{{
		MCPID:          "mcp/" + assetID + "@current",
		CredentialMode: autopilot.CredentialModeWorkspace,
		ToolPolicies:   map[string]managed.ToolPolicy{"search": managed.ToolPolicyAllow},
	}}
	draft, err := s.SaveAgent(ctx, p, draft, 0)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := s.PreviewAgentRelease(ctx, p, "ws", draft.ID)
	if err != nil || !preview.AutomationAvailable || !preview.InteractionAvailable || len(preview.Blockers) != 0 {
		t.Fatalf("workspace MCP automation preflight: %+v %v", preview, err)
	}
	ver, err := s.PublishAgentRelease(ctx, p, "ws", draft.ID, autopilot.PublishInput{
		IdempotencyKey: "mcp", PreviewDigest: preview.PreviewDigest, ExpectedDraftRevision: preview.DraftRevision,
	})
	if err != nil || ver.ExecutionSpec == nil || !ver.AutomationAvailable || ver.ExecutionDigest == "" {
		t.Fatalf("workspace MCP publication: %+v %v", ver, err)
	}
	current = "2.0.0"
	if _, err := s.CreateSession(ctx, "ws", draft.ID, p.SubjectID, autopilot.CreateSessionInput{InitialMessage: "test"}); err != nil {
		t.Fatal(err)
	}
	material := orch.lastSubmitted.Nodes[0].Materialize
	if material == nil || len(material.MCPServers) != 1 || material.MCPServers[0].Name != "docs" {
		t.Fatalf("pinned MCP not materialized: %+v", material)
	}
	resolvedSpec, err := s.ResolvePublishedAgentVersion(ctx, p, "ws", draft.ID, 1)
	if err != nil || len(resolvedSpec.MCPBindings) != 1 || resolvedSpec.MCPBindings[0].Binding.MCPID != "mcp/"+assetID+"@1.2.3" {
		t.Fatalf("workspace MCP automation binding: spec=%+v err=%v", resolvedSpec, err)
	}
	policyEnabled = false
	if _, err := s.ResolvePublishedAgentVersion(ctx, p, "ws", draft.ID, 1); !errors.Is(err, autopilot.ErrReleaseUnavailable) {
		t.Fatalf("disabled MCP automation binding = %v, want ErrReleaseUnavailable", err)
	}
}

func TestPublishedOBOMCPWithoutWorkspaceEnvAndCredentialPrompt(t *testing.T) {
	const assetID = "0549f699-d51f-46a1-a1c3-478614d8dcf8"
	publisher := memberPrincipal("publisher", "ws", iam.WorkspaceMember)
	caller := memberPrincipal("caller", "ws", iam.WorkspaceMember)
	orch := newFakeOrch()
	var resolvedPrincipals []string
	var resolvedEnvs []string
	var missingAuth bool

	s := &autopilot.Service{
		Store: autopilot.NewMemoryStore(), Orch: orch, ResolvePublishedModel: testPublicationModel,
		ResolveActivePrincipal: func(_ context.Context, id string) (iam.Principal, error) {
			if id == publisher.SubjectID {
				return publisher, nil
			}
			return caller, nil
		},
		GetPublishedAsset: func(context.Context, iam.Principal, string) (assetlibrary.Asset, error) {
			return assetlibrary.Asset{LatestVersion: "1.0.0"}, nil
		},
		GetPublishedMCPPolicy: func(context.Context, string) (assetlibrary.MCPAssetPolicy, error) {
			return assetlibrary.MCPAssetPolicy{Enabled: true}, nil
		},
		ResolvePublishedCapability: func(_ context.Context, _ iam.Principal, _ string, _ automation.CapabilityRef) (assetlibrary.ResolvedCapability, error) {
			return assetlibrary.ResolvedCapability{Name: "obo-docs", Digest: strings.Repeat("a", 64), MCP: &assetlibrary.RemoteMCP{Name: "obo-docs"}}, nil
		},
		ResolveAuthorizedSessionMCP: func(_ context.Context, p iam.Principal, workspace, environment, _ string, bindings []autopilot.MCPBinding) ([]managed.MCPServerSpec, *managed.ToolPolicySet, error) {
			resolvedPrincipals = append(resolvedPrincipals, p.SubjectID)
			resolvedEnvs = append(resolvedEnvs, environment)
			if missingAuth {
				return nil, nil, &autopilot.MCPAuthorizationRequiredError{
					WorkspaceID: workspace, AssetID: assetID, MCPID: bindings[0].MCPID, Err: artifactruntime.ErrCredentialsRequired,
				}
			}
			return []managed.MCPServerSpec{{Name: "obo-docs", URL: "https://docs.example", Type: "http"}}, nil, nil
		},
	}

	draft := validAgent("ws")
	draft.Model = "gw::model"
	draft.EnvironmentID = "" // OBO MCP does NOT require a workspace environment.
	draft.MCPBindings = []autopilot.MCPBinding{{MCPID: "mcp/" + assetID + "@1.0.0", CredentialMode: autopilot.CredentialModeOBO}}
	draft, err := s.SaveAgent(iam.WithPrincipal(t.Context(), publisher), publisher, draft, 0)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := s.PreviewAgentRelease(iam.WithPrincipal(t.Context(), publisher), publisher, "ws", draft.ID)
	if err != nil || !preview.InteractionAvailable || preview.AutomationAvailable || !slices.Equal(preview.Blockers, []string{"mcp_automation_unavailable"}) {
		t.Fatalf("OBO preview = %+v, err=%v", preview, err)
	}
	ver, err := s.PublishAgentRelease(iam.WithPrincipal(t.Context(), publisher), publisher, "ws", draft.ID, autopilot.PublishInput{
		IdempotencyKey: "obo-pub", PreviewDigest: preview.PreviewDigest, ExpectedDraftRevision: preview.DraftRevision,
	})
	if err != nil || ver.ExecutionSpec == nil || len(ver.ExecutionSpec.MCPBindings) != 1 || ver.ExecutionSpec.MCPBindings[0].Binding.CredentialMode != autopilot.CredentialModeOBO {
		t.Fatalf("OBO publish = %+v, err=%v", ver, err)
	}
	if _, err := s.ResolvePublishedAgentVersion(iam.WithPrincipal(t.Context(), publisher), publisher, "ws", draft.ID, 1); !errors.Is(err, autopilot.ErrReleaseUnavailable) {
		t.Fatalf("OBO automation binding = %v, want ErrReleaseUnavailable", err)
	}

	// Caller with personal credentials resolves via their own principal.
	callerCtx := iam.WithPrincipal(t.Context(), caller)
	if _, err := s.CreateSession(callerCtx, "ws", draft.ID, caller.SubjectID, autopilot.CreateSessionInput{InitialMessage: "hi"}); err != nil {
		t.Fatalf("OBO CreateSession err = %v", err)
	}
	if len(resolvedPrincipals) != 1 || resolvedPrincipals[0] != caller.SubjectID || resolvedEnvs[0] != "" {
		t.Fatalf("resolvedPrincipals=%v resolvedEnvs=%v", resolvedPrincipals, resolvedEnvs)
	}

	// Caller missing personal credentials gets MCPAuthorizationRequiredError.
	missingAuth = true
	_, err = s.CreateSession(callerCtx, "ws", draft.ID, caller.SubjectID, autopilot.CreateSessionInput{InitialMessage: "hi"})
	var authErr *autopilot.MCPAuthorizationRequiredError
	if !errors.As(err, &authErr) || !errors.Is(err, autopilot.ErrMCPAuthRequired) || authErr.AssetID != assetID || authErr.WorkspaceID != "ws" {
		t.Fatalf("missing auth err = %v, want MCPAuthorizationRequiredError", err)
	}
}

func TestPublishPreviewGranularMCPBlockers(t *testing.T) {
	const assetID = "0549f699-d51f-46a1-a1c3-478614d8dcf8"
	owner := memberPrincipal("owner", "ws", iam.WorkspaceMember)
	ctx := iam.WithPrincipal(t.Context(), owner)

	var (
		policyEnabled = true
		deprecated    = false
		resolveErr    error
	)
	s := &autopilot.Service{
		Store: autopilot.NewMemoryStore(), Orch: newFakeOrch(), ResolvePublishedModel: testPublicationModel,
		ResolveEnvironmentImage: func(context.Context, string, string) (string, string, error) { return "", "", nil },
		GetPublishedAsset: func(context.Context, iam.Principal, string) (assetlibrary.Asset, error) {
			return assetlibrary.Asset{LatestVersion: "1.0.0"}, nil
		},
		GetPublishedMCPPolicy: func(context.Context, string) (assetlibrary.MCPAssetPolicy, error) {
			return assetlibrary.MCPAssetPolicy{Enabled: policyEnabled}, nil
		},
		ResolvePublishedCapability: func(context.Context, iam.Principal, string, automation.CapabilityRef) (assetlibrary.ResolvedCapability, error) {
			if resolveErr != nil {
				return assetlibrary.ResolvedCapability{}, resolveErr
			}
			return assetlibrary.ResolvedCapability{Name: "docs", Digest: strings.Repeat("a", 64), Deprecated: deprecated, MCP: &assetlibrary.RemoteMCP{Name: "docs"}}, nil
		},
		ResolveAuthorizedSessionMCP: func(context.Context, iam.Principal, string, string, string, []autopilot.MCPBinding) ([]managed.MCPServerSpec, *managed.ToolPolicySet, error) {
			return nil, nil, nil
		},
	}

	checkBlocker := func(name string, envID string, bindings []autopilot.MCPBinding, wantBlocker string) {
		t.Helper()
		draft := validAgent("ws")
		draft.ID = ""
		draft.Slug = ""
		draft.Model, draft.EnvironmentID, draft.MCPBindings = "gw::model", envID, bindings
		saved, err := s.SaveAgent(ctx, owner, draft, 0)
		if err != nil {
			t.Fatal(err)
		}
		preview, err := s.PreviewAgentRelease(ctx, owner, "ws", saved.ID)
		if err != nil {
			t.Fatalf("%s preview err = %v", name, err)
		}
		if preview.InteractionAvailable || !slices.Contains(preview.Blockers, wantBlocker) {
			t.Fatalf("%s blockers = %v, want %q", name, preview.Blockers, wantBlocker)
		}
	}

	checkBlocker("missing workspace env", "", []autopilot.MCPBinding{{MCPID: "mcp/" + assetID + "@1.0.0", CredentialMode: autopilot.CredentialModeWorkspace}}, "mcp_requires_workspace_environment")
	checkBlocker("duplicate mcp", "env-1", []autopilot.MCPBinding{{MCPID: "mcp/" + assetID + "@1.0.0"}, {MCPID: "mcp/" + assetID + "@current"}}, "mcp_duplicate_binding")

	policyEnabled = false
	checkBlocker("disabled mcp", "env-1", []autopilot.MCPBinding{{MCPID: "mcp/" + assetID + "@1.0.0"}}, "mcp_asset_disabled")
	policyEnabled = true

	deprecated = true
	checkBlocker("deprecated mcp", "env-1", []autopilot.MCPBinding{{MCPID: "mcp/" + assetID + "@1.0.0"}}, "mcp_asset_deprecated")
	deprecated = false

	resolveErr = assetlibrary.ErrNotFound
	checkBlocker("missing mcp asset", "env-1", []autopilot.MCPBinding{{MCPID: "mcp/" + assetID + "@1.0.0"}}, "mcp_asset_unavailable")
	resolveErr = nil

	s.ValidateWorkspaceEnvironmentMCP = func(_ context.Context, _ iam.Principal, _, _ string, _ automation.CapabilityRef) error {
		return artifactruntime.ErrCredentialsRequired
	}
	checkBlocker("missing workspace env mcp creds", "env-1", []autopilot.MCPBinding{{MCPID: "mcp/" + assetID + "@1.0.0", CredentialMode: autopilot.CredentialModeWorkspace}}, "workspace_mcp_configuration_unavailable:docs")
	s.ValidateWorkspaceEnvironmentMCP = func(_ context.Context, _ iam.Principal, _, _ string, _ automation.CapabilityRef) error {
		return fmt.Errorf("%w: API_KEY,ORG_ID", artifactruntime.ErrCredentialsRequired)
	}
	checkBlocker("missing workspace env mcp keys", "env-1", []autopilot.MCPBinding{{MCPID: "mcp/" + assetID + "@1.0.0", CredentialMode: autopilot.CredentialModeWorkspace}}, "workspace_mcp_configuration_unavailable:docs:API_KEY,ORG_ID")
	s.ValidateWorkspaceEnvironmentMCP = nil
	prevResolve := s.ResolvePublishedCapability
	s.ResolvePublishedCapability = func(ctx context.Context, p iam.Principal, ws string, ref automation.CapabilityRef) (assetlibrary.ResolvedCapability, error) {
		res, err := prevResolve(ctx, p, ws, ref)
		if err != nil {
			return res, err
		}
		res.MCP = &assetlibrary.RemoteMCP{Source: gatewayapi.Source{Auth: gatewayapi.Authentication{Type: gatewayapi.AuthTypeEnterpriseConnector}}}
		return res, nil
	}
	draftBase := validAgent("ws")
	draftBase.ID, draftBase.Slug = "", ""
	draftBase.Model, draftBase.EnvironmentID = "gw::model", "env-1"
	draftBase.MCPBindings = []autopilot.MCPBinding{{MCPID: "mcp/" + assetID + "@1.0.0", CredentialMode: autopilot.CredentialModeWorkspace}}
	if _, err := s.SaveAgent(ctx, owner, draftBase, 0); !errors.Is(err, autopilot.ErrInvalid) {
		t.Fatalf("save enterprise connector with workspace mode = %v, want ErrInvalid", err)
	}
	s.ResolvePublishedCapability = prevResolve
	draft, err := s.SaveAgent(ctx, owner, draftBase, 0)
	if err != nil {
		t.Fatal(err)
	}
	s.ResolvePublishedCapability = func(ctx context.Context, p iam.Principal, ws string, ref automation.CapabilityRef) (assetlibrary.ResolvedCapability, error) {
		res, err := prevResolve(ctx, p, ws, ref)
		if err != nil {
			return res, err
		}
		res.MCP = &assetlibrary.RemoteMCP{Source: gatewayapi.Source{Auth: gatewayapi.Authentication{Type: gatewayapi.AuthTypeEnterpriseConnector}}}
		return res, nil
	}
	preview, err := s.PreviewAgentRelease(ctx, owner, "ws", draft.ID)
	if err != nil || !slices.Contains(preview.Blockers, "mcp_bot_credential_mode_required") {
		t.Fatalf("enterprise connector preview blockers = %+v, %v", preview.Blockers, err)
	}
	draft.MCPBindings = []autopilot.MCPBinding{{MCPID: "mcp/" + assetID + "@1.0.0", CredentialMode: autopilot.CredentialModeBot}}
	draft, err = s.SaveAgent(ctx, owner, draft, draft.Revision)
	if err != nil {
		t.Fatal(err)
	}
	previewBot, err := s.PreviewAgentRelease(ctx, owner, "ws", draft.ID)
	if err != nil || !slices.Contains(previewBot.Blockers, "mcp_bot_im_binding_required") {
		t.Fatalf("enterprise connector bot without IM binding blockers = %+v, %v", previewBot.Blockers, err)
	}
}
