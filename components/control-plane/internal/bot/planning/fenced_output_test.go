package flowplanner

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

// 分析和生成均可能带围栏；必须完成同一规划链路，不能仅在分析时兼容。
func TestPlannerAcceptsSingleJSONFence(t *testing.T) {
	for _, fence := range []string{"```json\n", "```\n", "```JSON\r\n"} {
		t.Run(strings.TrimSpace(fence), func(t *testing.T) {
			calls := 0
			agent := newRuntimeAgentForTest(t, phaseRuntimeFunc(func(_ context.Context, _ agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
				calls++
				text := stagedAnalysisJSON
				if calls > 1 {
					text = stagedGeneratedJSON
				}
				return stagedResult(" \n" + fence + text + "\n```\n "), nil
			}), newRuntimeAgentSession())
			proposal, err := agent.Propose(runtimeAgentContext(t), runtimeAgentRequest())
			if err != nil || calls != 2 || len(proposal.WorkNodes) != 1 {
				t.Fatalf("calls=%d proposal=%+v err=%v", calls, proposal, err)
			}
		})
	}
}

func TestPlannerFenceDoesNotRelaxJSONContract(t *testing.T) {
	for _, text := range []string{
		"Here is the result:\n```json\n" + stagedAnalysisJSON + "\n```",
		"```json\n" + stagedAnalysisJSON + "\n```\nExplanation",
		"```json\n" + stagedAnalysisJSON,
		"```json\n" + stagedAnalysisJSON + "\n```\n```json\n{}\n```",
		"```yaml\n" + stagedAnalysisJSON + "\n```",
		"```json\n{}\n```",
		"```json\n" + stagedAnalysisJSON + " {}\n```",
		"```json\n{\"objective\":\"cut off\n```",
	} {
		var analysis TaskAnalysis
		if err := decodePlanningOutput(text, analysisStructuredOutput(), &analysis); !errors.Is(err, ErrInvalidProposal) {
			t.Fatalf("accepted invalid response: %q: %v", text, err)
		}
	}
	var analysis TaskAnalysis
	text := "```json\n" + strings.Replace(stagedAnalysisJSON, `"constraints":[]`, `"constraints":null`, 1) + "\n```"
	if err := decodePlanningOutput(text, analysisStructuredOutput(), &analysis); err == nil || !strings.Contains(err.Error(), "[schema_validation] /constraints") {
		t.Fatalf("fence hid the actual schema error: %v", err)
	}
}
