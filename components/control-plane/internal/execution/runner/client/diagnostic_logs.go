package runnerclient

import (
	"context"
	"fmt"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	runnercontract "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

// ReadDiagnosticLogs 只接受语义合同中的日志源；旧 Runner 错误沿能力边界返回。
func (c *V1Client) ReadDiagnosticLogs(ctx context.Context, request runnercontract.DiagnosticLogsRequest) (runnercontract.DiagnosticLogs, error) {
	if !request.Valid() {
		return runnercontract.DiagnosticLogs{}, runnerport.ErrInvalidRequest
	}
	response, err := c.client.ReadDiagnosticLogs(ctx, &runnerv1.ReadDiagnosticLogsRequest{
		WorkspaceId: request.WorkspaceID, TaskId: request.TaskID, WorkNodeId: request.WorkNodeID,
		Attempt: int64(request.Attempt), Generation: int64(request.Generation), Source: request.Source, Limit: int64(request.Limit),
	})
	if err != nil {
		return runnercontract.DiagnosticLogs{}, mapV1Error(ctx.Err(), "read task diagnostic logs", err)
	}
	if err := validateDiagnosticLogScope(request, response); err != nil {
		return runnercontract.DiagnosticLogs{}, err
	}
	result := runnercontract.DiagnosticLogs{
		TaskID: response.GetTaskId(), WorkNodeID: response.GetWorkNodeId(), Attempt: int(response.GetAttempt()), Generation: int(response.GetGeneration()), Logs: []runnercontract.DiagnosticLog{},
	}
	for _, log := range response.GetLogs() {
		if log.GetSource() != request.Source || len(log.GetText()) > request.Limit || len(log.GetName()) > 256 {
			return runnercontract.DiagnosticLogs{}, fmt.Errorf("%w: invalid diagnostic log bounds", runnerport.ErrProtocolViolation)
		}
		result.Logs = append(result.Logs, runnercontract.DiagnosticLog{Source: log.GetSource(), Name: log.GetName(), Scope: log.GetScope(), Text: log.GetText(), Truncated: log.GetTruncated(), ModifiedAt: log.GetModifiedAt()})
	}
	return result, nil
}

func validateDiagnosticLogScope(request runnercontract.DiagnosticLogsRequest, response *runnerv1.ReadDiagnosticLogsResponse) error {
	if response.GetTaskId() != request.TaskID || response.GetWorkNodeId() != request.WorkNodeID || len(response.GetLogs()) > 3 {
		return fmt.Errorf("%w: invalid diagnostic log response", runnerport.ErrProtocolViolation)
	}
	if request.Attempt > 0 && response.GetAttempt() != int64(request.Attempt) || request.Generation > 0 && response.GetGeneration() != int64(request.Generation) {
		return fmt.Errorf("%w: diagnostic attempt changed", runnerport.ErrProtocolViolation)
	}
	return nil
}
