package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type taskCreatorRecorder struct {
	calls     int
	input     taskcontract.CreateRequest
	principal identity.Principal
	err       error
}

func (creator *taskCreatorRecorder) Create(ctx context.Context, input taskcontract.CreateRequest) (string, error) {
	creator.calls++
	creator.input = input
	creator.principal, _ = identity.PrincipalFromContext(ctx)
	return "task-1", creator.err
}

func TestTaskActionExecutorOverridesAuthorityFields(t *testing.T) {
	creator := &taskCreatorRecorder{}
	executor, err := workspaceagent.NewTaskActionExecutor(workspaceagent.TaskActionExecutorConfig{Tasks: creator})
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	result, err := executor.Execute(t.Context(), workspaceagent.ActionExecutionRequest{ProposalID: "p1", ConversationID: "c1", WorkspaceID: "workspace-a", UserID: "user-a", Principal: principal, Kind: workspaceagent.ActionTaskCreate, IdempotencyKey: "workspace-agent-proposal:p1", Payload: json.RawMessage(`{"workspaceId":"workspace-a","title":"修复登录","modelRef":{"gatewayId":"gateway","model":"model"},"createdByUserId":"attacker","idempotencyKey":"attacker"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if result.ResourceKind != "task" || result.Link != "/w/workspace-a/tasks/task-1" || result.ResourceID != "task-1" || creator.input.CreationSource == nil || creator.input.CreationSource.ProposalID != "p1" || creator.input.CreationSource.ConversationID != "c1" || creator.input.CreationSource.WorkspaceID != "workspace-a" || creator.input.CreationSource.UserID != "user-a" || creator.calls != 1 || creator.input.CreatedByUserID != "user-a" || creator.input.IdempotencyKey != "workspace-agent-proposal:p1" || creator.principal.SubjectID != "user-a" {
		t.Fatalf("result=%#v calls=%d input=%#v", result, creator.calls, creator.input)
	}
}

func TestTaskActionExecutorPropagatesTaskCreatorFailure(t *testing.T) {
	creator := &taskCreatorRecorder{err: taskpolicy.ErrTokenExhausted}
	executor, err := workspaceagent.NewTaskActionExecutor(workspaceagent.TaskActionExecutorConfig{Tasks: creator})
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	result, err := executor.Execute(t.Context(), workspaceagent.ActionExecutionRequest{ProposalID: "p1", ConversationID: "c1", WorkspaceID: "workspace-a", UserID: "user-a", Principal: principal, Kind: workspaceagent.ActionTaskCreate, IdempotencyKey: "workspace-agent-proposal:p1", Payload: json.RawMessage(`{"workspaceId":"workspace-a","title":"修复登录"}`)})
	if !errors.Is(err, taskpolicy.ErrTokenExhausted) || result.ResourceKind != "" || result.ResourceID != "" || result.Link != "" || len(result.Receipt) != 0 || creator.calls != 1 {
		t.Fatalf("result=%#v err=%v calls=%d", result, err, creator.calls)
	}
}

func TestTaskActionExecutorRejectsMismatchedActionIdentity(t *testing.T) {
	creator := &taskCreatorRecorder{}
	executor, err := workspaceagent.NewTaskActionExecutor(workspaceagent.TaskActionExecutorConfig{Tasks: creator})
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	_, err = executor.Execute(t.Context(), workspaceagent.ActionExecutionRequest{ProposalID: "p1", ConversationID: "c1", WorkspaceID: "workspace-a", UserID: "user-b", Principal: principal, Kind: workspaceagent.ActionTaskCreate, IdempotencyKey: "workspace-agent-proposal:p1", Payload: json.RawMessage(`{"workspaceId":"workspace-a"}`)})
	if !errors.Is(err, workspaceagent.ErrForbidden) || creator.calls != 0 {
		t.Fatalf("err=%v calls=%d", err, creator.calls)
	}
}

func TestTaskActionExecutorRejectsHistoricalLocalIntent(t *testing.T) {
	creator := &taskCreatorRecorder{}
	executor, err := workspaceagent.NewTaskActionExecutor(workspaceagent.TaskActionExecutorConfig{Tasks: creator})
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	_, err = executor.Execute(t.Context(), workspaceagent.ActionExecutionRequest{ProposalID: "p1", ConversationID: "c1", WorkspaceID: "workspace-a", UserID: "user-a", Principal: principal, Kind: workspaceagent.ActionTaskCreate, IdempotencyKey: "old-local", Payload: json.RawMessage(`{"workspaceId":"workspace-a","executionTarget":{"kind":"local_machine","machineId":"old-machine"}}`)})
	if !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) || creator.calls != 0 {
		t.Fatalf("err=%v calls=%d", err, creator.calls)
	}
}

func TestTaskActionExecutorRejectsUntrustedSourceAndMissingProposalBinding(t *testing.T) {
	creator := &taskCreatorRecorder{}
	executor, err := workspaceagent.NewTaskActionExecutor(workspaceagent.TaskActionExecutorConfig{Tasks: creator})
	if err != nil {
		t.Fatal(err)
	}
	p := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	action := workspaceagent.ActionExecutionRequest{ProposalID: "p1", ConversationID: "c1", WorkspaceID: "workspace-a", UserID: "user-a", Principal: p, Kind: workspaceagent.ActionTaskCreate, IdempotencyKey: "workspace-agent-proposal:p1", Payload: json.RawMessage(`{"workspaceId":"workspace-a","creationSource":{"proposalId":"fake"}}`)}
	if _, err = executor.Execute(t.Context(), action); !errors.Is(err, workspaceagent.ErrInvalid) || creator.calls != 0 {
		t.Fatalf("forged source accepted: %v", err)
	}
	action.Payload = json.RawMessage(`{"workspaceId":"workspace-a"}`)
	action.ConversationID = ""
	if _, err = executor.Execute(t.Context(), action); !errors.Is(err, workspaceagent.ErrInvalid) || creator.calls != 0 {
		t.Fatalf("missing binding accepted: %v", err)
	}
}

func TestTaskActionExecutorRejectsInaccessibleWorkspace(t *testing.T) {
	creator := &taskCreatorRecorder{}
	executor, err := workspaceagent.NewTaskActionExecutor(workspaceagent.TaskActionExecutorConfig{Tasks: creator})
	if err != nil {
		t.Fatal(err)
	}
	action := workspaceagent.ActionExecutionRequest{ProposalID: "p1", ConversationID: "c1", WorkspaceID: "workspace-a", UserID: "user-a", Principal: identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-b"}}, Kind: workspaceagent.ActionTaskCreate, IdempotencyKey: "workspace-agent-proposal:p1", Payload: json.RawMessage(`{"workspaceId":"workspace-a"}`)}
	if _, err := executor.Execute(t.Context(), action); !errors.Is(err, workspaceagent.ErrForbidden) || creator.calls != 0 {
		t.Fatalf("unavailable workspace accepted: %v", err)
	}
}
