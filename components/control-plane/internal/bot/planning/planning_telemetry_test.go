package flowplanner

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

type planningTelemetryRuntimeFunc func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error)

func (run planningTelemetryRuntimeFunc) Run(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	return run(ctx, request)
}

func TestPlanningTurnReportsFailedRuntimeUsage(t *testing.T) {
	wantErr := errors.New("provider failed")
	var observed PlanningModelCall
	agent := &RuntimeAgent{
		runtime: planningTelemetryRuntimeFunc(func(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
			usage := agentruntime.Usage{InputTokens: 21, OutputTokens: 4, TotalTokens: 25, ModelCalls: 1}
			request.Observer.ObserveRuntimeCall(ctx, agentruntime.RuntimeCallObservation{Kind: agentruntime.RuntimeCallModel, Phase: agentruntime.RuntimeCallFailed, CallID: "model-1", StartedAt: time.Now().UTC(), Usage: usage, Err: wantErr})
			return agentruntime.RuntimeResult{Usage: usage}, wantErr
		}),
		budget:              RuntimeAgentConfig{}.Budget,
		observePlanningCall: func(_ context.Context, event PlanningModelCall) error { observed = event; return nil },
	}
	turn := planningTurn{agent: agent, request: Request{TaskID: "task-1", WorkspaceID: "workspace-1", Revision: 1}, model: modelconfig.FrozenModel{Model: "planner-model"}}

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, err := turn.run(ctx, "generation", "system", map[string]string{"intent": "test"}, nil, nil)
	if err == nil {
		t.Fatal("expected runtime failure")
	}
	if observed.TaskID != "task-1" || observed.WorkspaceID != "workspace-1" || observed.Phase != "generation" || observed.ModelID != "planner-model" {
		t.Fatalf("unexpected planning identity: %+v", observed)
	}
	if observed.Usage.InputTokens != 21 || observed.Usage.OutputTokens != 4 || observed.Usage.TotalTokens != 25 || observed.Err == nil {
		t.Fatalf("failed planning usage was not observed: %+v", observed)
	}
	if observed.CallID != "model-1" || observed.PhaseState != agentruntime.RuntimeCallFailed {
		t.Fatalf("per-call identity lost: %+v", observed)
	}
}

func TestPlanningTurnReportsToolLifecycle(t *testing.T) {
	var observed PlanningModelCall
	agent := &RuntimeAgent{runtime: planningTelemetryRuntimeFunc(func(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		started := time.Now().Add(-time.Millisecond).UTC()
		request.Observer.ObserveRuntimeCall(ctx, agentruntime.RuntimeCallObservation{Kind: agentruntime.RuntimeCallTool, Phase: agentruntime.RuntimeCallCompleted, CallID: "tool-1", ToolName: "catalog.search", StartedAt: started, EndedAt: started.Add(time.Millisecond)})
		return agentruntime.RuntimeResult{Usage: agentruntime.Usage{ModelCalls: 1}}, nil
	}), budget: RuntimeAgentConfig{}.Budget, observePlanningCall: func(_ context.Context, event PlanningModelCall) error { observed = event; return nil }}
	turn := planningTurn{agent: agent, request: Request{TaskID: "task-1", WorkspaceID: "workspace-1", Revision: 1}, model: modelconfig.FrozenModel{Model: "planner-model"}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, err := turn.run(ctx, "generation", "system", map[string]string{"intent": "test"}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if observed.Kind != agentruntime.RuntimeCallTool || observed.ToolName != "catalog.search" || observed.CallID != "tool-1" || observed.EndedAt.IsZero() {
		t.Fatalf("planning tool lifecycle lost: %+v", observed)
	}
}
