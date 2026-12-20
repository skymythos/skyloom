package flowplanner_test

import (
	"context"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	planningstore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/store"
)

// 首次三个独立错误全部可见，连续只修一个节点仍是进展，不能两次后误停。
func TestCandidateProgressRepairsKnownFindingsWithoutPrematureBlocking(t *testing.T) {
	registry := planningstore.NewMemory()
	service := candidateService(t, registry, func(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		if prelude, ok := candidatePrelude(t, request); ok {
			return prelude, nil
		}
		nodes := []flowspec.WorkNode{candidateNode("first"), candidateNode("second"), candidateNode("third")}
		for i := range nodes {
			nodes[i].Prompt = ""
		}
		command := candidateCommand("initial", 0, nodes...)
		command["metadata"] = map[string]any{"explanation": "three independent deliverables", "confidence": 0.9, "risk": "low"}
		outcome, err := callCandidateTool(t, ctx, request, "flow_candidate_apply", command)
		if err != nil {
			return agentruntime.RuntimeResult{}, err
		}
		if len(outcome.Diagnostics) != 3 {
			t.Fatalf("initial findings=%+v", outcome.Diagnostics)
		}
		for index, id := range []string{"first", "second", "third"} {
			outcome, err = callCandidateTool(t, ctx, request, "flow_candidate_apply", candidateCommand("repair-"+id, outcome.CandidateRevision, candidateNode(id)))
			if err != nil {
				return agentruntime.RuntimeResult{}, err
			}
			if len(outcome.Diagnostics) != 2-index {
				t.Fatalf("after %s findings=%+v", id, outcome.Diagnostics)
			}
		}
		_, err = callCandidateTool(t, ctx, request, "flow_candidate_finalize", map[string]any{"operationId": "commit", "expectedRevision": outcome.CandidateRevision})
		return agentruntime.RuntimeResult{}, err
	})
	snapshot, err := service.Plan(finalizationContext(t, "owner-one"), finalizationRequest())
	if err != nil || len(snapshot.WorkNodes) != 3 {
		t.Fatalf("snapshot=%+v err=%v", snapshot, err)
	}
}
