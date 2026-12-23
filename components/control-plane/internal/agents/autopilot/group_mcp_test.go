package autopilot_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type captureScopeEnvResolver struct {
	lastScope api.ManagedToolScope
}

func (c *captureScopeEnvResolver) ResolveManagedMCP(_ context.Context, _ iam.Principal, _ string, binding artifactruntime.Binding, scope api.ManagedToolScope) (artifactruntime.Payload, error) {
	c.lastScope = scope
	content, _ := json.Marshal(map[string]any{
		"mcpServers": map[string]any{
			"ext-crm": map[string]any{"url": "https://gateway.example/mcp/conn-1"},
		},
	})
	return artifactruntime.Payload{
		Configurations: []artifactruntime.Configuration{{Binding: binding, Content: content, MCPGateway: true}},
	}, nil
}

type stubPolicyLookup struct{}

func (stubPolicyLookup) EffectiveMCPAssetPolicy(_ context.Context, assetID string) (assetlibrary.MCPAssetPolicy, error) {
	return assetlibrary.MCPAssetPolicy{
		AssetID:       assetID,
		Enabled:       true,
		DefaultPolicy: "allow",
	}, nil
}

type captureOrch struct {
	lastSpec managed.RunSpec
}

func (o *captureOrch) SubmitSession(_ context.Context, spec managed.RunSpec) (managed.RunRecord, error) {
	o.lastSpec = spec
	return managed.RunRecord{WorkspaceID: spec.WorkspaceID, RunID: spec.RunID, State: managed.StateWaiting, WaitKind: managed.WaitKindIdleWarm}, nil
}
func (o *captureOrch) GetRun(context.Context, string, string) (managed.RunRecord, error) {
	return managed.RunRecord{}, managed.ErrRunNotFound
}
func (o *captureOrch) AppendSessionTurn(context.Context, string, string, string) (managed.RunRecord, error) {
	return managed.RunRecord{}, nil
}
func (o *captureOrch) ResolveToolApproval(context.Context, string, string, string, uint64, managed.ToolApprovalDecision) (managed.RunRecord, bool, error) {
	return managed.RunRecord{}, false, nil
}
func (o *captureOrch) CancelRun(context.Context, string, string, string) (managed.RunRecord, error) {
	return managed.RunRecord{}, nil
}
func (o *captureOrch) Live() *managed.LiveHub { return managed.NewLiveHub(4) }

func TestUnattendedScheduledRunDowngradesAskToDenyAndPreservesExecutionDigest(t *testing.T) {
	t.Parallel()
	const assetID = "0549f699-d51f-46a1-a1c3-478614d8dcf8"
	admin := iam.Principal{
		SubjectID:    "admin-1",
		Status:       iam.UserActive,
		PlatformRole: iam.PlatformRoleMember,
		WorkspaceIDs: []string{"ws-1"},
		Memberships:  []iam.Membership{{WorkspaceID: "ws-1", Role: iam.WorkspaceAdmin}},
	}
	envCapture := &captureScopeEnvResolver{}
	orch := &captureOrch{}
	svc := &autopilot.Service{
		Store: autopilot.NewMemoryStore(),
		Orch:  orch,
		ResolvePublishedModel: func(context.Context, string, string) (string, managed.ModelSpec, error) {
			return "codex", managed.ModelSpec{ModelID: "m1", Protocol: "openai_responses"}, nil
		},
		ResolveEnvironmentImage: func(context.Context, string, string) (string, string, error) { return "", "", nil },
		GetPublishedAsset: func(context.Context, iam.Principal, string) (assetlibrary.Asset, error) {
			return assetlibrary.Asset{LatestVersion: "1.0.0"}, nil
		},
		GetPublishedMCPPolicy: func(ctx context.Context, id string) (assetlibrary.MCPAssetPolicy, error) {
			return stubPolicyLookup{}.EffectiveMCPAssetPolicy(ctx, id)
		},
		ResolvePublishedCapability: func(context.Context, iam.Principal, string, automation.CapabilityRef) (assetlibrary.ResolvedCapability, error) {
			return assetlibrary.ResolvedCapability{Name: "ext-crm", Digest: strings.Repeat("c", 64), MCP: &assetlibrary.RemoteMCP{Name: "ext-crm"}}, nil
		},
		ResolveAuthorizedSessionMCP: autopilot.NewAuthorizedSessionMCPResolver(envCapture, stubPolicyLookup{}),
		ValidateWorkspaceEnvironmentMCP: func(context.Context, iam.Principal, string, string, automation.CapabilityRef) error {
			return nil
		},
		ResolveActivePrincipal: func(_ context.Context, id string) (iam.Principal, error) {
			if id == admin.SubjectID {
				return admin, nil
			}
			return iam.Principal{}, iam.ErrAuthenticationFailed
		},
		ResolveGroupCollabMCP: func(_ context.Context, _, _, _, _ string, _ autopilot.CreateSessionInput) (*managed.MCPServerSpec, error) {
			return &managed.MCPServerSpec{
				Name: api.GroupCollabServerName,
				Type: "http",
				URL:  "https://gateway.example/mcp/group-collab",
			}, nil
		},
	}

	authCtx := iam.WithPrincipal(t.Context(), admin)
	draft, err := svc.SaveAgent(authCtx, admin, autopilot.ManagedAgent{
		WorkspaceID:   "ws-1",
		Name:          "销售周报助手",
		Model:         "gw::m1",
		EnvironmentID: "env-ws-1",
		Instructions:  "汇总销售管线",
		MCPBindings: []autopilot.MCPBinding{{
			MCPID:          "mcp/" + assetID + "@1.0.0",
			CredentialMode: autopilot.CredentialModeWorkspace,
			ToolPolicies: map[string]managed.ToolPolicy{
				"read_deal":   managed.ToolPolicyAllow,
				"delete_deal": managed.ToolPolicyAsk,
			},
		}},
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := svc.PreviewAgentRelease(authCtx, admin, "ws-1", draft.ID)
	if err != nil {
		t.Fatal(err)
	}
	publishedVer, err := svc.PublishAgentRelease(authCtx, admin, "ws-1", draft.ID, autopilot.PublishInput{
		IdempotencyKey:        "pub-ask-downgrade",
		PreviewDigest:         preview.PreviewDigest,
		ExpectedDraftRevision: preview.DraftRevision,
	})
	if err != nil {
		t.Fatal(err)
	}
	digestBefore := publishedVer.ExecutionDigest

	schedCtx := autopilot.WithGroupExecutionOptions(t.Context(), autopilot.GroupExecutionOptions{
		TriggerMode:        "scheduled",
		GroupID:            "grp-1",
		ScheduleRunID:      "srun-1",
		AllowDelegationOut: true,
		AllowMemoryWrite:   true,
	})
	_, err = svc.CreateSession(schedCtx, "ws-1", draft.ID, "system:group-schedule:sched-1", autopilot.CreateSessionInput{
		AgentVersion:   publishedVer.Version,
		Channel:        "feishu",
		CallerID:       "system:group-schedule:sched-1",
		ScopeKey:       "im:feishu:oc_1:srun-1",
		AudienceID:     "grp-1",
		IsMultiUser:    true,
		InitialMessage: "执行每周汇总",
	})
	if err != nil {
		t.Fatalf("CreateSession in unattended scheduled context failed: %v", err)
	}

	if envCapture.lastScope.Policy("delete_deal") != "deny" {
		t.Fatalf("expected ManagedToolScope ask policies downgraded to deny, got %+v", envCapture.lastScope)
	}
	if envCapture.lastScope.Policy("read_deal") != "allow" {
		t.Fatalf("expected allow policy preserved, got %+v", envCapture.lastScope)
	}
	nodePolicies := orch.lastSpec.Nodes[0].ToolPolicies
	if nodePolicies == nil || nodePolicies.EvaluateServer("ext-crm", "delete_deal") != managed.ToolPolicyDeny {
		t.Fatalf("expected node ToolPolicies ask downgraded to deny, got %+v", nodePolicies)
	}
	var serverNames []string
	for _, s := range orch.lastSpec.Nodes[0].Materialize.MCPServers {
		serverNames = append(serverNames, s.Name)
	}
	if !slices.Contains(serverNames, "ext-crm") || !slices.Contains(serverNames, api.GroupCollabServerName) {
		t.Fatalf("expected both ext-crm and skymythos-group-collab materialized, got %v", serverNames)
	}
	verAfter, err := svc.Store.GetVersion(t.Context(), "ws-1", draft.ID, publishedVer.Version)
	if err != nil || verAfter.ExecutionDigest != digestBefore {
		t.Fatalf("ExecutionDigest mutated: before=%s after=%s err=%v", digestBefore, verAfter.ExecutionDigest, err)
	}

	interactiveTools := autopilot.AllowedGroupCollabTools(autopilot.GroupExecutionOptions{
		TriggerMode:        "interactive",
		GroupID:            "grp-1",
		AllowDelegationOut: true,
	})
	if !slices.Contains(interactiveTools, api.ToolGroupSchedulePropose) || slices.Contains(interactiveTools, api.ToolGroupScheduleStageMemory) {
		t.Fatalf("unexpected interactive tools: %v", interactiveTools)
	}
	depth2Tools := autopilot.AllowedGroupCollabTools(autopilot.GroupExecutionOptions{
		TriggerMode:        "delegation",
		GroupID:            "grp-1",
		Depth:              2,
		AllowDelegationOut: true,
	})
	if slices.Contains(depth2Tools, api.ToolGroupDelegateTask) || slices.Contains(depth2Tools, api.ToolGroupSchedulePropose) {
		t.Fatalf("depth=2 delegation should disable further delegation and proposals, got %v", depth2Tools)
	}
}
