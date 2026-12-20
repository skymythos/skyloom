package application

import (
	"context"
	"errors"
	"testing"

	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func TestWorkflowTargetsUseSamePlatformPlanner(t *testing.T) {
	t.Parallel()
	calls := 0
	failure := errors.New("platform planner reached")
	platform, err := flowplanner.New(flowplanner.Config{Agent: flowplanner.AgentFunc(func(context.Context, flowplanner.AgentRequest) (flowplanner.Proposal, error) {
		calls++
		return flowplanner.Proposal{}, failure
	})})
	if err != nil {
		t.Fatal(err)
	}
	local := remotetask.CreateRequest{ModelSource: executionmanifest.ModelSourceLocalCLI, ExecutionTarget: taskcontract.ExecutionTarget{Kind: taskcontract.ExecutionLocalMachine, MachineID: "machine-a"}, LocalCLI: &executionmanifest.LocalCLISelection{MachineID: "machine-a", ProfileID: "coding-main", ProfileRevision: "revision-a", RuntimeID: "claude", ModelID: "deepseek"}}
	cloud := remotetask.CreateRequest{}
	cloud.ModelRef.GatewayID, cloud.ModelRef.Model = "gateway-a", "cloud-profile"
	for _, test := range []struct {
		name, profile string
		request       remotetask.CreateRequest
	}{{"sandbox", "cloud-profile", cloud}} {
		t.Run(test.name, func(t *testing.T) {
			planner, profile, err := workflowPlannerForRequest(platform, test.request)
			if err != nil || planner != platform || profile != test.profile {
				t.Fatalf("planner=%p profile=%s err=%v", planner, profile, err)
			}
			_, err = planner.Plan(t.Context(), flowplanner.Request{TaskID: "task-a", WorkspaceID: "workspace-a", Intent: "implement requested change", Revision: 1, Policy: flowplanner.CapabilityPolicy{Models: []string{profile}}})
			if !errors.Is(err, failure) {
				t.Fatalf("platform planner not reached: %v", err)
			}
		})
	}
	if calls != 1 {
		t.Fatalf("platform calls=%d", calls)
	}
	if _, _, err := workflowPlannerForRequest(platform, local); !errors.Is(err, executioncore.ErrTargetUnavailable) {
		t.Fatalf("retired target not rejected: %v", err)
	}
	for _, mutate := range []func(*remotetask.CreateRequest){
		func(r *remotetask.CreateRequest) { r.ModelSource = "unknown" },
		func(r *remotetask.CreateRequest) { r.ExecutionTarget.MachineID = "different-machine" },
		func(r *remotetask.CreateRequest) { r.LocalCLI = nil },
		func(r *remotetask.CreateRequest) { r.ModelRef.Model = "cloud-profile" },
		func(r *remotetask.CreateRequest) { r.ModelSource = executionmanifest.ModelSourcePlatform },
	} {
		request := local
		mutate(&request)
		if _, _, err := workflowPlannerForRequest(platform, request); !errors.Is(err, executioncore.ErrInvalidIntent) && !errors.Is(err, executioncore.ErrTargetUnavailable) {
			t.Fatalf("invalid selection accepted: %v", err)
		}
	}
	if _, _, err := workflowPlannerForRequest(nil, local); !errors.Is(err, flowplanner.ErrInvalidConfig) {
		t.Fatal(err)
	}
}
