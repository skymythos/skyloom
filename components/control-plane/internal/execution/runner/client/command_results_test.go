package runnerclient

import (
	"context"
	"errors"
	"testing"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
)

type commandResultServer struct {
	runnerv1.UnimplementedRunnerServiceServer
	response *runnerv1.GetCommandResultResponse
	request  *runnerv1.GetCommandResultRequest
}

func (s *commandResultServer) GetCommandResult(_ context.Context, request *runnerv1.GetCommandResultRequest) (*runnerv1.GetCommandResultResponse, error) {
	s.request = request
	return s.response, nil
}

func TestCommandResultClientMapsReadOnlyContract(t *testing.T) {
	for _, test := range []struct {
		wire runnerv1.CommandResultStatus
		want runnerport.CommandResultStatus
	}{
		{runnerv1.CommandResultStatus_COMMAND_RESULT_STATUS_NOT_FOUND, runnerport.CommandResultNotFound},
		{runnerv1.CommandResultStatus_COMMAND_RESULT_STATUS_IN_PROGRESS, runnerport.CommandResultInProgress},
		{runnerv1.CommandResultStatus_COMMAND_RESULT_STATUS_OUTCOME_UNKNOWN, runnerport.CommandResultOutcomeUnknown},
		{runnerv1.CommandResultStatus_COMMAND_RESULT_STATUS_CONFLICT, runnerport.CommandResultConflict},
		{runnerv1.CommandResultStatus_COMMAND_RESULT_STATUS_COMPLETED, runnerport.CommandResultCompleted},
	} {
		t.Run(string(test.want), func(t *testing.T) {
			server := &commandResultServer{response: &runnerv1.GetCommandResultResponse{Status: test.wire}}
			if test.want == runnerport.CommandResultCompleted {
				server.response.Execution = &runnerv1.ExecutionProjection{TaskId: "task", WorkspaceId: "workspace", ExecutionGeneration: 4, Status: runnerv1.ExecutionStatus_EXECUTION_STATUS_FAILED, ApprovalJournal: []*runnerv1.ApprovalRecordProjection{{CommandId: "key", ApprovalId: "approval", Decision: runnerv1.ApprovalDecision_APPROVAL_DECISION_TIMEOUT}}}
			}
			client := newTestV1Client(t, server, "runner-secret")
			result, err := client.GetCommandResult(t.Context(), runnerport.ApplyCommandRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "workspace", TaskID: "task"}, RequestedByUserID: "actor", IdempotencyKey: "key", Command: runnerport.ApprovalDecisionCommand{ApprovalID: "approval", Decision: runnerport.ApprovalApprove, ExpectedExecutionGeneration: 4}})
			if err != nil || result.Status != test.want {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if server.request.GetRequestedByUserId() != "actor" || server.request.GetIdempotencyKey() != "key" || server.request.GetCommand().GetApprovalDecision().GetExpectedExecutionGeneration() != 4 {
				t.Fatalf("identity=%v", server.request)
			}
			if test.want == runnerport.CommandResultCompleted && (result.Execution == nil || result.Execution.ApprovalJournal[0].Decision != runnerport.ApprovalTimeout) {
				t.Fatalf("lost actual decision: %+v", result)
			}
		})
	}
}

func TestCommandResultClientRejectsMalformedEvidence(t *testing.T) {
	for _, response := range []*runnerv1.GetCommandResultResponse{
		{},
		{Status: runnerv1.CommandResultStatus_COMMAND_RESULT_STATUS_COMPLETED},
		{Status: runnerv1.CommandResultStatus_COMMAND_RESULT_STATUS_COMPLETED, Execution: &runnerv1.ExecutionProjection{TaskId: "other", WorkspaceId: "workspace", Status: runnerv1.ExecutionStatus_EXECUTION_STATUS_RUNNING}},
		{Status: runnerv1.CommandResultStatus_COMMAND_RESULT_STATUS_OUTCOME_UNKNOWN, Execution: &runnerv1.ExecutionProjection{}},
	} {
		client := newTestV1Client(t, &commandResultServer{response: response}, "runner-secret")
		_, err := client.GetCommandResult(t.Context(), runnerport.ApplyCommandRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "workspace", TaskID: "task"}, Command: runnerport.PauseCommand{}})
		if !errors.Is(err, runnerport.ErrProtocolViolation) {
			t.Fatalf("malformed %v: %v", response, err)
		}
	}
}
