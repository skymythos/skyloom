package flowplanner

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
)

func TestReuseFlowHydratesExactDependenciesWithinSharedBudget(t *testing.T) {
	template := PlanningAssetReference{Kind: PlanningAssetWorkNode, Name: "delivery", Version: "1.0.0", Digest: strings.Repeat("a", 64)}
	skill := PlanningAssetReference{Kind: PlanningAssetSkill, Name: "review", Version: "1.0.0", Digest: strings.Repeat("b", 64)}
	mcp := PlanningAssetReference{Kind: PlanningAssetMCP, Name: "issues", Version: "3.0.0", Digest: strings.Repeat("c", 64)}
	refs := []PlanningAssetReference{template, skill, mcp}
	node := flowspec.WorkNode{ID: "execute", Title: "Execute", Kind: flowspec.WorkNodeTemplate, Template: &flowspec.WorkNodeReference{Name: template.Name, Version: template.Version, Digest: template.Digest}, Model: "old-model", Outputs: []string{"result"}, Skills: []string{"review@1.0.0"}, MCP: []string{"issues"}}
	node2 := node
	node2.ID = "verify"
	content, _ := json.Marshal(map[string]any{"title": "Delivery", "worknodes": []flowspec.WorkNode{node, node2}, "assets": refs})
	matching := newFlowMatchSession(newRuntimeAgentSession())
	matching.details[flowMatchReferenceKey(stagedReuseReference)] = content
	decision := FlowDecision{Mode: "reuse", Selected: &stagedReuseReference, Reason: "same contract", Confidence: 0.9, Risk: RiskLow}
	for _, test := range []struct {
		name        string
		budget      int
		tamper      bool
		wantFailure bool
	}{{"exact", 3, false, false}, {"budget", 2, false, true}, {"digest", 3, true, true}} {
		t.Run(test.name, func(t *testing.T) {
			inner := &reuseDependencySession{runtimeAgentSession: newRuntimeAgentSession(), refs: refs, tamper: test.tamper}
			session := newPlanningBudgetSession(inner, "workspace-a", test.budget)
			proposal, err := reuseMatchedFlow(t.Context(), runtimeAgentRequest().Request, matching, session, decision)
			if test.wantFailure {
				if err == nil {
					t.Fatal("invalid dependency reuse accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(inner.seen, refs) || session.remaining() != 0 {
				t.Fatalf("gets=%+v remaining=%d", inner.seen, session.remaining())
			}
			if len(proposal.WorkNodes) != 2 || proposal.WorkNodes[0].Model != "coding" || !reflect.DeepEqual(proposal.WorkNodes[0].Skills, node.Skills) || !reflect.DeepEqual(proposal.WorkNodes[0].MCP, node.MCP) {
				t.Fatalf("reused nodes=%+v", proposal.WorkNodes)
			}
		})
	}
}

type reuseDependencySession struct {
	*runtimeAgentSession
	refs   []PlanningAssetReference
	seen   []PlanningAssetReference
	tamper bool
}

func (session *reuseDependencySession) ExecuteRuntimeTool(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	var args struct {
		WorkspaceID string `json:"workspaceId"`
		Name        string `json:"name"`
		Version     string `json:"version"`
		Digest      string `json:"digest"`
	}
	if json.Unmarshal(call.Arguments, &args) != nil || args.WorkspaceID != "workspace-a" {
		return nil, errors.New("invalid bound workspace")
	}
	for _, ref := range session.refs {
		if call.Name == string(ref.Kind)+"_get__v1" && args.Name == ref.Name && args.Version == ref.Version && args.Digest == ref.Digest {
			session.seen = append(session.seen, ref)
			if session.tamper {
				ref.Digest = strings.Repeat("d", 64)
			}
			return json.Marshal(map[string]any{"reference": ref, "content": map[string]any{}})
		}
	}
	return nil, errors.New("unexpected search or floating dependency")
}
