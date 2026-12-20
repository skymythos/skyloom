package flowplanner

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

func codePlanJSON(t *testing.T, ordered bool) string {
	t.Helper()
	nodes := []map[string]any{}
	for _, id := range []string{"implement", "verify", "fix"} {
		dependencies, inputs := []string{}, []string{"task.input"}
		if id == "verify" {
			dependencies, inputs = []string{"implement"}, []string{"implement.result"}
		}
		if id == "fix" && ordered {
			dependencies, inputs = []string{"verify"}, []string{"verify.result"}
		}
		nodes = append(nodes, map[string]any{
			"id": id, "title": id, "kind": "generated", "template": nil,
			"prompt": "完成请求并记录准确代码版本与回归证据。", "model": "coding",
			"dependsOn": dependencies, "inputs": inputs, "outputs": []string{"result"},
			"skills": []string{}, "mcp": []string{}, "promoteChanges": id != "verify",
		})
	}
	raw, err := json.Marshal(map[string]any{
		"source":      map[string]string{"kind": "generated", "flowId": "", "version": "", "digest": ""},
		"explanation": "实现与自测同责，独立验证之后按证据修复。", "confidence": 0.9, "risk": "low", "worknodes": nodes,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestGeneratedCodePlanSchemaAndPromotionOrder(t *testing.T) {
	output, err := proposalStructuredOutput([]string{"coding"})
	if err != nil {
		t.Fatal(err)
	}
	validator, err := compileProposalOutputSchema(output.Schema)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, raw string
		invalid   bool
	}{
		{"ordered writers", codePlanJSON(t, true), false},
		{"parallel writers", codePlanJSON(t, false), true},
		{"missing explicit intent", strings.ReplaceAll(codePlanJSON(t, true), `"promoteChanges":true,`, ""), true},
		{"publication policy injection", strings.Replace(codePlanJSON(t, true), `"worknodes":`, `"policy":{"allowRemotePush":true},"worknodes":`, 1), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := decodeGeneratedProposal(tc.raw, validator)
			if (err != nil) != tc.invalid {
				t.Fatalf("decode = %+v, %v", p, err)
			}
			if !tc.invalid && (!p.WorkNodes[0].PromoteChanges || p.WorkNodes[1].PromoteChanges || !p.WorkNodes[2].PromoteChanges) {
				t.Fatal("代码推进意图丢失")
			}
		})
	}
}

func TestGenerationRepairsUnorderedWritersAndFreezesGuidance(t *testing.T) {
	calls := 0
	agent, err := NewRuntimeAgent(RuntimeAgentConfig{
		Models: runtimeAgentModelResolver(), ToolSessions: &runtimeAgentSessionFactory{session: newRuntimeAgentSession()},
		Runtime: phaseRuntimeFunc(func(_ context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
			calls++
			if calls == 1 {
				return stagedResult(stagedAnalysisJSON), nil
			}
			if !strings.Contains(request.SystemPrompt, planningGuidance()) {
				t.Fatal("实际模型调用未携带规划 Skill")
			}
			if calls == 2 {
				return stagedResult(codePlanJSON(t, false)), nil
			}
			if calls != 3 || !strings.Contains(request.UserMessage, "failedCandidate") {
				t.Fatal("缺少受控纠正上下文")
			}
			return stagedResult(codePlanJSON(t, true)), nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	service, err := New(Config{Agent: agent})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := service.Plan(runtimeAgentContext(t), runtimeAgentRequest().Request)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 3 || VerifySnapshotDigest(snapshot) != nil {
		t.Fatalf("calls=%d snapshot=%+v", calls, snapshot)
	}
	for _, node := range snapshot.WorkNodes {
		if node.PromoteChanges != (node.ID != "verify") {
			t.Fatalf("冻结代码推进意图错误: %+v", node)
		}
	}
}
