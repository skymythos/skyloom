package managed

import (
	"strings"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestToolPolicySetServerIsolationAndHasNonAllowRules(t *testing.T) {
	policy := &ToolPolicySet{
		Default: ToolPolicyAllow,
		Servers: map[string]*ToolPolicySet{
			"github": {
				Default: ToolPolicyAllow,
				Tools: map[string]ToolPolicy{
					"delete_item": ToolPolicyDeny,
					"create_item": ToolPolicyAsk,
				},
			},
			"jira": {
				Default: ToolPolicyAllow,
				Tools: map[string]ToolPolicy{
					"delete_item": ToolPolicyAllow,
				},
			},
		},
	}
	if !policy.HasNonAllowRules() {
		t.Fatal("expected HasNonAllowRules to detect ask/deny inside Servers")
	}
	if got := policy.EvaluateServer("github", "delete_item"); got != ToolPolicyDeny {
		t.Fatalf("expected github delete_item deny, got %s", got)
	}
	if got := policy.EvaluateServer("jira", "delete_item"); got != ToolPolicyAllow {
		t.Fatalf("expected jira delete_item allow, got %s", got)
	}
	if got := policy.EvaluateServer("github", "create_item"); got != ToolPolicyAsk {
		t.Fatalf("expected github create_item ask, got %s", got)
	}

	cloned := cloneToolPolicySet(policy)
	cloned.Servers["github"].Tools["delete_item"] = ToolPolicyAllow
	if policy.EvaluateServer("github", "delete_item") != ToolPolicyDeny {
		t.Fatal("cloneToolPolicySet shared Servers map with original")
	}
}

func TestResolveAmbiguousACPTargets(t *testing.T) {
	policy := &ToolPolicySet{Servers: map[string]*ToolPolicySet{
		"docs": {Default: ToolPolicyAsk, Tools: map[string]ToolPolicy{"delete": ToolPolicyDeny}},
		"repo": {Default: ToolPolicyAllow},
	}}
	for _, tc := range []struct {
		server, tool string
		want         ToolPolicy
	}{
		{"", "read", ToolPolicyAsk},
		{"", "delete", ToolPolicyDeny},
		{"repo", "delete", ToolPolicyAllow},
		{"unknown", "delete", ToolPolicyDeny},
		{"fusion-managed", "read", ToolPolicyAllow},
		{"repo", "", ToolPolicyDeny},
	} {
		if got := policy.EvaluateServer(tc.server, tc.tool); got != tc.want {
			t.Errorf("%q:%q = %s, want %s", tc.server, tc.tool, got, tc.want)
		}
	}
	if (toolApprovalGrant{ApprovalID: "a", ServerName: "repo", ToolName: "read"}).matches("docs", "read", "") {
		t.Fatal("approval leaked to another server")
	}
	srv, tool, _ := extractACPPermissionTarget([]byte(`{"toolCall":{"title":"mcp__docs__delete","_meta":{"mcpServer":"repo"}}}`))
	if policy.EvaluateServer(srv, tool) != ToolPolicyDeny {
		t.Fatalf("conflicting ACP target resolved to %q:%q", srv, tool)
	}
}

func TestHandleACPPermissionRequestEnforcesServerPolicies(t *testing.T) {
	policy := &ToolPolicySet{
		Default: ToolPolicyAllow,
		Servers: map[string]*ToolPolicySet{
			"github": {
				Default: ToolPolicyAllow,
				Tools: map[string]ToolPolicy{
					"delete_issue": ToolPolicyDeny,
					"merge_pr":     ToolPolicyAsk,
				},
			},
		},
	}

	t.Run("deny rejects without parking", func(t *testing.T) {
		var sent strings.Builder
		res, stage, err := handleACPLine(&sent, RemoteACPOptions{
			Node: NodeSpec{ID: "agent", ToolPolicies: policy},
		}, `{"jsonrpc":"2.0","id":10,"method":"session/request_permission","params":{"sessionId":"s1","toolCall":{"toolCallId":"tc-1","title":"mcp__github__delete_issue","rawInput":{"id":1}},"options":[{"optionId":"once","name":"Allow once","kind":"allow_once"},{"optionId":"deny","name":"Reject","kind":"reject_once"}]}}`,
			NodeResult{}, acpStageAwaitPrompt, &acpOutputBuffer{}, nil)
		if err != nil || stage != acpStageAwaitPrompt || res.State == string(StateWaiting) {
			t.Fatalf("expected deny to reject without waiting, got res=%+v stage=%v err=%v", res, stage, err)
		}
		if !strings.Contains(sent.String(), `"optionId":"deny"`) {
			t.Fatalf("expected reject_once selected, got %q", sent.String())
		}
	})

	t.Run("ask parks WaitKindApproval when not pre-approved", func(t *testing.T) {
		var sent strings.Builder
		res, stage, err := handleACPLine(&sent, RemoteACPOptions{
			Attempt: 2,
			Node:    NodeSpec{ID: "agent", ToolPolicies: policy},
		}, `{"jsonrpc":"2.0","id":11,"method":"session/request_permission","params":{"sessionId":"s1","toolCall":{"toolCallId":"tc-2","title":"mcp__github__merge_pr","rawInput":{"pr":42}},"options":[{"optionId":"once","name":"Allow once","kind":"allow_once"},{"optionId":"deny","name":"Reject","kind":"reject_once"}]}}`,
			NodeResult{}, acpStageAwaitPrompt, &acpOutputBuffer{}, nil)
		if err != nil || stage != acpStageDone || res.State != string(StateWaiting) || res.PendingApproval == nil {
			t.Fatalf("expected waiting approval, got res=%+v stage=%v err=%v", res, stage, err)
		}
		if res.PendingApproval.ToolName != "github:merge_pr" || res.PendingApproval.Attempt != 2 || !strings.Contains(res.PendingApproval.ArgumentsJSON, `"pr":42`) {
			t.Fatalf("unexpected PendingApproval: %+v", res.PendingApproval)
		}
		if !strings.Contains(sent.String(), `"optionId":"deny"`) {
			t.Fatalf("expected clean rejection sent to child before parking, got %q", sent.String())
		}
	})

	t.Run("ask auto-approves when pre-approved on resumed turn", func(t *testing.T) {
		emptyHash, err := api.ToolArgumentsHash(nil)
		if err != nil {
			t.Fatal(err)
		}
		var sent strings.Builder
		res, stage, err := handleACPLine(&sent, RemoteACPOptions{
			Node:            NodeSpec{ID: "agent", ToolPolicies: policy},
			approvalGrant:   toolApprovalGrant{ApprovalID: "apr", ServerName: "github", ToolName: "merge_pr", ArgumentsHash: emptyHash},
			confirmApproval: func() (bool, error) { return true, nil },
		}, `{"jsonrpc":"2.0","id":12,"method":"session/request_permission","params":{"sessionId":"s1","toolCall":{"toolCallId":"tc-3","title":"mcp__github__merge_pr"},"options":[{"optionId":"once","name":"Allow once","kind":"allow_once"},{"optionId":"deny","name":"Reject","kind":"reject_once"}]}}`,
			NodeResult{}, acpStageAwaitPrompt, &acpOutputBuffer{}, nil)
		if err != nil || stage != acpStageAwaitPrompt || res.State == string(StateWaiting) || res.PendingApproval != nil {
			t.Fatalf("expected pre-approved ask tool to run, got res=%+v stage=%v err=%v", res, stage, err)
		}
		if !strings.Contains(sent.String(), `"optionId":"once"`) {
			t.Fatalf("expected allow_once selected, got %q", sent.String())
		}
	})
}
