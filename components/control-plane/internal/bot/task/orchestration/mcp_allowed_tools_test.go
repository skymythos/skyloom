package remotetask

import (
	"slices"
	"testing"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration/mcpcrop"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestValidateArtifactConfigurationSelectionAllowedTools(t *testing.T) {
	lock := sandbox.CapabilityLock{
		Skills: []sandbox.SkillBundleLock{{ID: "skill-a", Version: "1.0.0"}},
		RemoteMCP: []sandbox.RemoteMCPLock{
			{ID: "mcp-a", ServerName: "github", Version: "1.0.0"},
		},
	}

	valid := artifactruntime.Selection{
		EnvironmentID: "default",
		Artifacts: []artifactruntime.Binding{
			{Kind: "mcp", ID: "mcp-a", Version: "1.0.0", TemplateVersion: "1.0.0", AllowedTools: []string{"get_issue"}},
		},
	}
	if err := validateArtifactConfigurationSelection(valid, lock); err != nil {
		t.Fatalf("expected valid selection, got %v", err)
	}

	skillWithTools := artifactruntime.Selection{
		EnvironmentID: "default",
		Artifacts: []artifactruntime.Binding{
			{Kind: "skill", ID: "skill-a", Version: "1.0.0", TemplateVersion: "1.0.0", AllowedTools: []string{"foo"}},
		},
	}
	if err := validateArtifactConfigurationSelection(skillWithTools, lock); err == nil {
		t.Fatal("expected skill binding with allowedTools to be rejected")
	}

	badToolName := artifactruntime.Selection{
		EnvironmentID: "default",
		Artifacts: []artifactruntime.Binding{
			{Kind: "mcp", ID: "mcp-a", Version: "1.0.0", TemplateVersion: "1.0.0", AllowedTools: []string{"bad tool"}},
		},
	}
	if err := validateArtifactConfigurationSelection(badToolName, lock); err == nil {
		t.Fatal("expected invalid tool name to be rejected")
	}
}

func TestApplyFlowMCPToolScopesNarrowsSharedLeaseWithoutTouchingOtherServers(t *testing.T) {
	lock := sandbox.CapabilityLock{
		RemoteMCP: []sandbox.RemoteMCPLock{
			{ID: "mcp-gh", ServerName: "github", Version: "1.0.0"},
			{ID: "mcp-slack", ServerName: "slack", Version: "1.0.0"},
			{ID: "mcp-jira", ServerName: "jira", Version: "1.0.0"},
		},
	}
	frozen := &flowplanner.Snapshot{
		WorkNodes: []flowspec.WorkNode{
			{
				ID:                      "n1",
				EmployeeMCPToolPolicies: map[string]map[string]string{"mcp/mcp-gh@1.0.0": {"get_issue": "ask", "list_issues": "deny"}},
				MCP:                     []string{"mcp-gh@1.0.0", "mcp-slack@1.0.0", "mcp-jira@1.0.0"},
				MCPAllowedTools: map[string][]string{
					"mcp-gh@1.0.0":    {"get_issue", "list_issues"},
					"mcp-slack@1.0.0": {},
					"mcp-jira@1.0.0":  {"get_ticket"},
				},
			},
			{
				ID:                      "n2",
				EmployeeMCPToolPolicies: map[string]map[string]string{"mcp/mcp-gh@1.0.0": {"get_issue": "allow"}, "mcp/mcp-jira@1.0.0": {"get_issue": "deny"}},
				MCP:                     []string{"mcp-gh@1.0.0", "mcp-jira@1.0.0"},
				MCPAllowedTools: map[string][]string{
					"mcp-gh@1.0.0": {"create_comment", "get_issue"},
				},
			},
		},
	}

	selection := &artifactruntime.Selection{
		EnvironmentID: "default",
		Artifacts: []artifactruntime.Binding{
			{Kind: "mcp", ID: "mcp-gh", Version: "1.0.0", TemplateVersion: "1.0.0"},
			{Kind: "mcp", ID: "mcp-slack", Version: "1.0.0", TemplateVersion: "1.0.0", AllowedTools: []string{"post_message"}},
			{Kind: "mcp", ID: "mcp-jira", Version: "1.0.0", TemplateVersion: "1.0.0", AllowedTools: []string{"get_ticket", "search_issues"}},
		},
	}

	got := mcpcrop.ApplyFlowMCPToolScopes(selection, frozen, lock)
	if !slices.Equal(got.Artifacts[0].AllowedTools, []string{"get_issue"}) {
		t.Fatalf("expected shared Flow intersection for mcp-gh, got %#v", got.Artifacts[0].AllowedTools)
	}
	if got.Artifacts[1].AllowedTools == nil || len(got.Artifacts[1].AllowedTools) != 0 {
		t.Fatalf("expected mcp-slack narrowed to non-nil empty slice [], got %#v", got.Artifacts[1].AllowedTools)
	}
	if !slices.Equal(got.Artifacts[2].AllowedTools, []string{"get_ticket"}) {
		t.Fatalf("expected unrestricted Flow node n2 to preserve n1 narrowing for mcp-jira, got %#v", got.Artifacts[2].AllowedTools)
	}

	if got.Artifacts[0].MCPToolPolicies["get_issue"] != "ask" || got.Artifacts[0].MCPToolPolicies["list_issues"] != "deny" ||
		got.Artifacts[1].MCPToolPolicies != nil || got.Artifacts[2].MCPToolPolicies["get_issue"] != "deny" || selection.Artifacts[0].MCPToolPolicies != nil {
		t.Fatalf("expected isolated, strict bindings without mutating selection: %#v", got.Artifacts)
	}

	narrowSelection := &artifactruntime.Selection{
		EnvironmentID: "default",
		Artifacts: []artifactruntime.Binding{
			{Kind: "mcp", ID: "mcp-gh", Version: "1.0.0", TemplateVersion: "1.0.0", AllowedTools: []string{"get_issue", "delete_repo"}},
		},
	}
	narrowed := mcpcrop.ApplyFlowMCPToolScopes(narrowSelection, frozen, lock)
	if !slices.Equal(narrowed.Artifacts[0].AllowedTools, []string{"get_issue"}) {
		t.Fatalf("expected intersection [get_issue], got %#v", narrowed.Artifacts[0].AllowedTools)
	}
}
