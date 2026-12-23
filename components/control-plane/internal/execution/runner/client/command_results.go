package runnerclient

import (
	"context"
	"fmt"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
)

var _ runnerport.CommandResultReader = (*V1Client)(nil)

// GetCommandResult 读取原命令持久回执，不调用执行入口或自动重试。
func (c *V1Client) GetCommandResult(ctx context.Context, request runnerport.ApplyCommandRequest) (runnerport.CommandResult, error) {
	command, err := protoCommand(request.Command)
	if err != nil {
		return runnerport.CommandResult{}, err
	}
	response, err := c.client.GetCommandResult(ctx, &runnerv1.GetCommandResultRequest{WorkspaceId: request.WorkspaceID, TaskId: request.TaskID, RequestedByUserId: request.RequestedByUserID, IdempotencyKey: request.IdempotencyKey, Command: command})
	if err != nil {
		return runnerport.CommandResult{}, mapV1Error(ctx.Err(), "get command result", err)
	}
	result := runnerport.CommandResult{}
	switch response.GetStatus() {
	case runnerv1.CommandResultStatus_COMMAND_RESULT_STATUS_NOT_FOUND:
		result.Status = runnerport.CommandResultNotFound
	case runnerv1.CommandResultStatus_COMMAND_RESULT_STATUS_IN_PROGRESS:
		result.Status = runnerport.CommandResultInProgress
	case runnerv1.CommandResultStatus_COMMAND_RESULT_STATUS_OUTCOME_UNKNOWN:
		result.Status = runnerport.CommandResultOutcomeUnknown
	case runnerv1.CommandResultStatus_COMMAND_RESULT_STATUS_CONFLICT:
		result.Status = runnerport.CommandResultConflict
	case runnerv1.CommandResultStatus_COMMAND_RESULT_STATUS_COMPLETED:
		result.Status = runnerport.CommandResultCompleted
		value, err := execution(response.GetExecution())
		if err != nil {
			return runnerport.CommandResult{}, err
		}
		if value.WorkspaceID != request.WorkspaceID || value.TaskID != request.TaskID {
			return runnerport.CommandResult{}, fmt.Errorf("%w: command result scope mismatch", runnerport.ErrProtocolViolation)
		}
		result.Execution = &value
	default:
		return runnerport.CommandResult{}, fmt.Errorf("%w: unknown command result status", runnerport.ErrProtocolViolation)
	}
	if result.Status != runnerport.CommandResultCompleted && response.GetExecution() != nil {
		return runnerport.CommandResult{}, fmt.Errorf("%w: incomplete command has execution result", runnerport.ErrProtocolViolation)
	}
	return result, nil
}
