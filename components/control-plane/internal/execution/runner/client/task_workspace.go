package runnerclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	taskworkspace "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
	"google.golang.org/grpc/status"
)

var _ runnerport.TaskWorkspaceClient = (*V1Client)(nil)

func (c *V1Client) TaskWorkspace(ctx context.Context, request taskworkspace.Request, actor string) (taskworkspace.Response, error) {
	if err := validateTaskWorkspaceCall(c, request, actor); err != nil {
		return taskworkspace.Response{}, runnerport.ErrInvalidRequest
	}
	target, err := protoTaskWorkspaceScope(request.Target, request.Operation == "resolve")
	if err != nil {
		return taskworkspace.Response{}, fmt.Errorf("%w: task workspace scope integer is invalid", runnerport.ErrInvalidRequest)
	}
	response, err := c.client.TaskWorkspace(ctx, &runnerv1.TaskWorkspaceRequest{
		Target: target, Area: request.Area, Operation: request.Operation,
		PayloadJson: append([]byte(nil), request.Payload...), RequestedByUserId: actor,
	})
	if err != nil {
		if code, ok := taskWorkspaceErrorCode(err); ok {
			return taskworkspace.Response{}, &runnerport.TaskWorkspaceError{Code: code}
		}
		return taskworkspace.Response{}, mapV1Error(ctx.Err(), "task workspace", err)
	}
	return decodeTaskWorkspaceResponse(response, request)
}

func validateTaskWorkspaceCall(client *V1Client, request taskworkspace.Request, actor string) error {
	if client == nil || client.client == nil || !request.Valid() || strings.TrimSpace(actor) == "" || len(request.Payload) > 12<<20 {
		return runnerport.ErrInvalidRequest
	}
	return nil
}

func decodeTaskWorkspaceResponse(response *runnerv1.TaskWorkspaceResponse, request taskworkspace.Request) (taskworkspace.Response, error) {
	if response == nil || len(response.GetDataJson()) == 0 {
		return taskworkspace.Response{}, fmt.Errorf("%w: empty task workspace response", runnerport.ErrProtocolViolation)
	}
	var result taskworkspace.Response
	decoder := json.NewDecoder(bytes.NewReader(response.GetDataJson()))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&result) != nil || decoder.Decode(new(any)) != io.EOF || !json.Valid(result.Payload) || result.Area != request.Area {
		return taskworkspace.Response{}, fmt.Errorf("%w: malformed task workspace response", runnerport.ErrProtocolViolation)
	}
	if err := validateTaskWorkspaceResponse(result, request); err != nil {
		return taskworkspace.Response{}, err
	}
	return result, nil
}

func validateTaskWorkspaceResponse(result taskworkspace.Response, request taskworkspace.Request) error {
	if request.Operation == "resolve" {
		if result.Target.WorkspaceID != request.Target.WorkspaceID || result.Target.TaskID != request.Target.TaskID || result.Target.WorkNodeID != request.Target.WorkNodeID || !result.Target.Valid() {
			return fmt.Errorf("%w: resolved task workspace scope does not match request", runnerport.ErrProtocolViolation)
		}
	} else if result.Target != request.Target {
		return fmt.Errorf("%w: task workspace response scope mismatch", runnerport.ErrProtocolViolation)
	}
	return nil
}

func protoTaskWorkspaceScope(value taskworkspace.Scope, resolve bool) (*runnerv1.TaskWorkspaceScope, error) {
	convert := uint64FromPositiveInt
	attemptConvert := int64FromPositiveInt
	if resolve {
		convert = uint64FromNonnegativeInt
		attemptConvert = int64FromNonnegativeInt
	}
	attempt, err := attemptConvert(value.Attempt)
	if err != nil {
		return nil, err
	}
	executionGeneration, err := convert(value.ExecutionGeneration)
	if err != nil {
		return nil, err
	}
	runtimeGeneration, err := convert(value.RuntimeGeneration)
	if err != nil {
		return nil, err
	}
	return &runnerv1.TaskWorkspaceScope{
		WorkspaceId: value.WorkspaceID, TaskId: value.TaskID, WorkNodeId: value.WorkNodeID,
		Attempt: attempt, ExecutionGeneration: executionGeneration,
		RuntimeGeneration: runtimeGeneration, SessionId: value.SessionID,
	}, nil
}

func int64FromPositiveInt(value int) (int64, error) {
	if value < 1 {
		return 0, fmt.Errorf("integer must be positive")
	}
	return strconv.ParseInt(strconv.Itoa(value), 10, 64)
}

func int64FromNonnegativeInt(value int) (int64, error) {
	if value < 0 {
		return 0, fmt.Errorf("integer must not be negative")
	}
	return strconv.ParseInt(strconv.Itoa(value), 10, 64)
}

func uint64FromPositiveInt(value int) (uint64, error) {
	if value < 1 {
		return 0, fmt.Errorf("integer must be positive")
	}
	return strconv.ParseUint(strconv.Itoa(value), 10, 64)
}

func uint64FromNonnegativeInt(value int) (uint64, error) {
	if value < 0 {
		return 0, fmt.Errorf("integer must not be negative")
	}
	return strconv.ParseUint(strconv.Itoa(value), 10, 64)
}

func taskWorkspaceErrorCode(err error) (string, bool) {
	remote, ok := status.FromError(err)
	if !ok {
		return "", false
	}
	code, found := strings.CutPrefix(remote.Message(), "workspace:")
	if !found || !knownTaskWorkspaceErrorCode(code) {
		return "", false
	}
	return code, true
}

func knownTaskWorkspaceErrorCode(code string) bool {
	switch code {
	case "invalid", "forbidden", "unavailable", "not_found", "stale_scope", "source_unproven", "writer_busy", "revision_conflict", "source_changed", "grant_busy", "grant_stale", "file_command_pending", "receipt_stale", "request_id_conflict":
		return true
	default:
		return false
	}
}
