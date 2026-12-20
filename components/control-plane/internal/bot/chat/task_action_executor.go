package workspaceagent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type TaskCreator interface {
	Create(context.Context, taskcontract.CreateRequest) (string, error)
}

type TaskActionExecutorConfig struct {
	Tasks TaskCreator
}

// TaskActionExecutor 绑定已批准动作的身份与幂等键，再由 TaskCreator 统一执行创建策略。
type TaskActionExecutor struct{ config TaskActionExecutorConfig }

func NewTaskActionExecutor(config TaskActionExecutorConfig) (*TaskActionExecutor, error) {
	if config.Tasks == nil {
		return nil, ErrInvalid
	}
	return &TaskActionExecutor{config: config}, nil
}

func (executor *TaskActionExecutor) Execute(ctx context.Context, action ActionExecutionRequest) (ActionResult, error) {
	if executor == nil || action.Kind != ActionTaskCreate || action.Principal.SubjectID == "" || action.Principal.SubjectID != action.UserID || !action.Principal.CanAccessWorkspace(action.WorkspaceID) || strings.TrimSpace(action.IdempotencyKey) == "" {
		return ActionResult{}, ErrForbidden
	}
	var request taskcontract.CreateRequest
	decoder := json.NewDecoder(bytes.NewReader(action.Payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || request.WorkspaceID != action.WorkspaceID {
		return ActionResult{}, ErrInvalid
	}
	if request.ExecutionTarget.IsLocal() {
		return ActionResult{}, ErrCapabilityUnavailable
	}
	if action.ProposalID == "" || action.ConversationID == "" || action.IdempotencyKey != "workspace-agent-proposal:"+action.ProposalID {
		return ActionResult{}, ErrInvalid
	}
	request.CreationSource = &taskcontract.TaskCreationSource{Kind: "chat_proposal", ProposalID: action.ProposalID, ConversationID: action.ConversationID, WorkspaceID: action.WorkspaceID, UserID: action.Principal.SubjectID}
	request.CreatedByUserID = action.Principal.SubjectID
	request.IdempotencyKey = action.IdempotencyKey
	taskID, err := executor.config.Tasks.Create(identity.WithPrincipal(ctx, action.Principal), request)
	if err != nil {
		return ActionResult{}, err
	}
	return ActionResult{ResourceKind: "task", ResourceID: taskID, Link: fmt.Sprintf("/w/%s/tasks/%s", request.WorkspaceID, taskID)}, nil
}

var _ ActionExecutor = (*TaskActionExecutor)(nil)
