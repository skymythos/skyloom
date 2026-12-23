package autopilot_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type sessionMCPFixture struct {
	policy assetlibrary.MCPAssetPolicy
	err    error
	config string
	scope  *api.ManagedToolScope
}

func (f sessionMCPFixture) EffectiveMCPAssetPolicy(context.Context, string) (assetlibrary.MCPAssetPolicy, error) {
	return f.policy, f.err
}

func (f sessionMCPFixture) ResolveManagedMCP(_ context.Context, _ iam.Principal, _ string, binding artifactruntime.Binding, scope api.ManagedToolScope) (artifactruntime.Payload, error) {
	if f.scope != nil {
		*f.scope = scope
	}
	return artifactruntime.Payload{Configurations: []artifactruntime.Configuration{{
		Binding: binding, Content: []byte(f.config),
	}}}, nil
}

func TestSessionMCPPolicyResolution(t *testing.T) {
	bindings := []autopilot.MCPBinding{{MCPID: "mcp/docs@v1"}}
	fixture := sessionMCPFixture{
		config: `{"mcpServers":{"docs-us":{"command":"docs"},"docs-jp":{"url":"https://example.com/docs"}}}`,
		policy: assetlibrary.MCPAssetPolicy{Enabled: true, DefaultPolicy: "ask"},
	}
	resolve := autopilot.NewSessionMCPResolver(fixture, fixture)
	servers, rules, err := resolve(t.Context(), "ws", "user", "", "session", bindings)
	if err != nil || len(servers) != 2 || rules == nil {
		t.Fatalf("resolve = %v, %v, %v", servers, rules, err)
	}
	for _, alias := range []string{"docs-us", "docs-jp"} {
		if rules.EvaluateServer(alias, "write") != managed.ToolPolicyAsk {
			t.Errorf("missing approval for %s", alias)
		}
	}
	for _, tc := range []struct {
		name   string
		lookup autopilot.MarketplacePolicyLookup
		want   error
	}{
		{"no policy source", nil, autopilot.ErrUnavailable},
		{"lookup failed", sessionMCPFixture{err: errors.New("down")}, autopilot.ErrUnavailable},
		{"disabled", sessionMCPFixture{}, autopilot.ErrReleaseUnavailable},
	} {
		_, _, err := autopilot.NewSessionMCPResolver(fixture, tc.lookup)(t.Context(), "ws", "user", "", "session", bindings)
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, err, tc.want)
		}
	}
	for _, config := range []string{fixture.config, `{"mcpServers":{"fusion-managed":{"command":"external"}}}`} {
		fixture.config = config
		_, _, err := autopilot.NewSessionMCPResolver(fixture, fixture)(t.Context(), "ws", "user", "", "session",
			append(bindings, autopilot.MCPBinding{MCPID: "mcp/repo@v1"}))
		if !errors.Is(err, autopilot.ErrReleaseUnavailable) {
			t.Errorf("conflicting servers accepted: %v", err)
		}
	}
}

func TestUnrestrictedServerKeepsItsOwnDefault(t *testing.T) {
	rules := autopilot.MergeToolPoliciesWithBaseline([]autopilot.MCPBinding{
		{MCPID: "docs", ToolPolicies: map[string]managed.ToolPolicy{"delete": managed.ToolPolicyDeny}},
		{MCPID: "repo"},
	}, nil, nil)
	if rules.EvaluateServer("repo", "delete") != managed.ToolPolicyAllow || rules.EvaluateServer("", "delete") != managed.ToolPolicyDeny {
		t.Fatal("expected server-specific defaults and conservative handling of missing server names")
	}
}

func TestMergeToolPoliciesWithBaselineIsolatesServersAndKeepsMarketplaceLimits(t *testing.T) {
	bindings := []autopilot.MCPBinding{
		{
			MCPID: "mcp/asset-github@1.0.0",
			ToolPolicies: map[string]managed.ToolPolicy{
				"delete_item": managed.ToolPolicyAllow, // attempts to relax Marketplace deny
				"create_item": managed.ToolPolicyAsk,
			},
		},
		{
			MCPID: "mcp/asset-jira@1.0.0",
			ToolPolicies: map[string]managed.ToolPolicy{
				"delete_item": managed.ToolPolicyAllow,
			},
		},
	}
	serverNames := map[string]string{
		"mcp/asset-github@1.0.0": "github",
		"mcp/asset-jira@1.0.0":   "jira",
	}
	baseline := map[string]assetlibrary.MCPAssetPolicy{
		"asset-github": {
			AssetID:       "asset-github",
			Enabled:       true,
			DefaultPolicy: assetlibrary.MCPToolPolicyAllow,
			ToolPolicies: map[string]assetlibrary.MCPToolExecutionPolicy{
				"delete_item": assetlibrary.MCPToolPolicyDeny,
			},
		},
		"asset-jira": {
			AssetID:       "asset-jira",
			Enabled:       true,
			DefaultPolicy: assetlibrary.MCPToolPolicyAsk,
			ToolPolicies:  map[string]assetlibrary.MCPToolExecutionPolicy{},
		},
	}

	merged := autopilot.MergeToolPoliciesWithBaseline(bindings, serverNames, baseline)
	if merged == nil {
		t.Fatal("expected merged policy set")
	}
	if got := merged.EvaluateServer("github", "delete_item"); got != managed.ToolPolicyDeny {
		t.Fatalf("expected Marketplace deny floor preserved for github delete_item, got %s", got)
	}
	if got := merged.EvaluateServer("github", "create_item"); got != managed.ToolPolicyAsk {
		t.Fatalf("expected github create_item ask, got %s", got)
	}
	if got := merged.EvaluateServer("jira", "delete_item"); got != managed.ToolPolicyAsk {
		t.Fatalf("expected jira delete_item to retain mandatory approval, got %s", got)
	}
	if got := merged.EvaluateServer("jira", "list_boards"); got != managed.ToolPolicyAsk {
		t.Fatalf("expected jira default ask inherited from Marketplace, got %s", got)
	}
}

func TestMarketplaceLimitsApplyBeforeBindingOverrides(t *testing.T) {
	for _, tc := range []struct {
		name           string
		enabled        bool
		base, exact    assetlibrary.MCPToolExecutionPolicy
		override, want managed.ToolPolicy
	}{
		{"disabled", false, "allow", "allow", "allow", "deny"},
		{"exact approval", true, "allow", "ask", "allow", "ask"},
		{"market exception", true, "deny", "allow", "ask", "ask"},
		{"tighten approval", true, "ask", "", "deny", "deny"},
		{"exact prohibition", true, "ask", "deny", "ask", "deny"},
		{"legacy", true, "", "", "ask", "ask"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := assetlibrary.MCPAssetPolicy{Enabled: tc.enabled, DefaultPolicy: tc.base}
			if tc.exact != "" {
				base.ToolPolicies = map[string]assetlibrary.MCPToolExecutionPolicy{"update": tc.exact}
			}
			policies := autopilot.MergeToolPoliciesWithBaseline(
				[]autopilot.MCPBinding{{MCPID: "mcp/asset@1.0.0", ToolPolicies: map[string]managed.ToolPolicy{"update": tc.override}}},
				map[string]string{"mcp/asset@1.0.0": "service"},
				map[string]assetlibrary.MCPAssetPolicy{"asset": base},
			)
			if got := policies.EvaluateServer("service", "update"); got != tc.want {
				t.Fatalf("update = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCreateSessionMaterializesResolvedMCPServersAndPolicies(t *testing.T) {
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	orch := newFakeOrch()
	var resolvedArgs []string
	svc := &autopilot.Service{
		Store: autopilot.NewMemoryStore(),
		Orch:  orch,
		ResolveSessionMCP: func(_ context.Context, workspaceID, actorID, envID, sessionID string, bindings []autopilot.MCPBinding) ([]managed.MCPServerSpec, *managed.ToolPolicySet, error) {
			resolvedArgs = []string{workspaceID, actorID, envID, sessionID, bindings[0].MCPID}
			return []managed.MCPServerSpec{
				{Name: "github", Type: "http", URL: "https://gw.example.com/mcp/abc", Headers: map[string]string{"Authorization": "Bearer lease"}},
			}, &managed.ToolPolicySet{
				Default: managed.ToolPolicyAllow,
				Servers: map[string]*managed.ToolPolicySet{
					"github": {Default: managed.ToolPolicyAsk},
				},
			}, nil
		},
		Now: func() time.Time { return now },
	}
	owner := memberPrincipal("u-owner", "ws-1", iam.WorkspaceMember)
	agent, err := svc.SaveAgent(t.Context(), owner, autopilot.ManagedAgent{
		WorkspaceID:   "ws-1",
		Slug:          "ops-bot",
		Name:          "Ops Bot",
		EnvironmentID: "env-prod",
		Instructions:  "Respond cleanly.",
		MCPBindings: []autopilot.MCPBinding{{
			MCPID:        "mcp/asset-github@1.0.0",
			ToolPolicies: map[string]managed.ToolPolicy{"create_issue": managed.ToolPolicyAsk},
		}},
	}, 0)
	if err != nil {
		t.Fatalf("SaveAgent: %v", err)
	}
	if _, err := svc.PublishAgent(t.Context(), owner, "ws-1", agent.ID); err != nil {
		t.Fatalf("PublishAgent: %v", err)
	}
	if _, err := svc.CreateSession(t.Context(), "ws-1", "ops-bot", "u-owner", autopilot.CreateSessionInput{AgentVersion: 1, InitialMessage: "hi"}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if len(resolvedArgs) != 5 || resolvedArgs[2] != "env-prod" || resolvedArgs[4] != "mcp/asset-github@1.0.0" {
		t.Fatalf("unexpected ResolveSessionMCP args: %#v", resolvedArgs)
	}
	node := orch.lastSubmitted.Nodes[0]
	if node.Materialize == nil || len(node.Materialize.MCPServers) != 1 || node.Materialize.MCPServers[0].Name != "github" {
		t.Fatalf("expected materialized MCP server on session node, got %#v", node.Materialize)
	}
	if node.ToolPolicies == nil || node.ToolPolicies.EvaluateServer("github", "any_tool") != managed.ToolPolicyAsk {
		t.Fatalf("expected resolved ToolPolicies on session node, got %#v", node.ToolPolicies)
	}
}

func TestManagedLeaseMatchesACPPolicy(t *testing.T) {
	var scope api.ManagedToolScope
	fixture := sessionMCPFixture{
		scope:  &scope,
		config: `{"mcpServers":{"docs-prod":{"url":"https://example.com/docs"}}}`,
		policy: assetlibrary.MCPAssetPolicy{Enabled: true, DefaultPolicy: "ask", ToolPolicies: map[string]assetlibrary.MCPToolExecutionPolicy{"read": "allow", "delete": "deny", "write": "allow"}},
	}
	bindings := []autopilot.MCPBinding{{MCPID: "mcp/docs@v1", ToolPolicies: map[string]managed.ToolPolicy{"delete": "allow", "write": "ask", "search": "deny", "new": "allow"}}}
	for _, legacy := range []bool{true, false} {
		var rules *managed.ToolPolicySet
		var err error
		if legacy {
			_, rules, err = autopilot.NewSessionMCPResolver(fixture, fixture)(t.Context(), "ws", "user", "", "session", bindings)
		} else {
			_, rules, err = autopilot.NewAuthorizedSessionMCPResolver(fixture, fixture)(t.Context(), iam.Principal{SubjectID: "user"}, "ws", "", "session", bindings)
		}
		if err != nil || rules == nil || scope.WorkspaceID != "ws" || scope.SessionID != "session" {
			t.Fatalf("legacy=%v: scope=%+v err=%v", legacy, scope, err)
		}
		for name, want := range map[string]string{"read": "allow", "delete": "deny", "write": "ask", "search": "deny", "new": "ask", "other": "ask"} {
			if scope.Policy(name) != want || string(rules.EvaluateServer("docs-prod", name)) != want {
				t.Errorf("legacy=%v tool=%s policy=%v scope=%+v", legacy, name, rules, scope)
			}
		}
	}
}
