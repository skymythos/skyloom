package workspaceagent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type projectThreadArguments struct {
	DeliveryID           string                 `json:"deliveryId"`
	DeliveryDigest       string                 `json:"deliveryDigest"`
	RequirementsRevision uint64                 `json:"requirementsRevision"`
	ExecutionGeneration  uint64                 `json:"executionGeneration"`
	ThreadID             string                 `json:"threadId"`
	Title                string                 `json:"title"`
	Objective            string                 `json:"objective"`
	Repositories         []string               `json:"repositories"`
	RuntimeID            string                 `json:"runtimeId"`
	ModelRef             *api.ThreadModelRef    `json:"modelRef"`
	Text                 string                 `json:"text"`
	Status               api.ThreadReviewStatus `json:"status"`
	Note                 string                 `json:"note"`
	ExpectedRevision     uint64                 `json:"expectedRevision"`
}

func (a *Application) executeProjectThreadTool(ctx context.Context, principal iam.Principal, turn Turn, scope projectThreadScope, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	if call.Name == "project_thread_dispatch_stop__v1" {
		return a.stopProjectThreadTool(ctx, principal, turn, scope, call)
	}
	if call.Name == "project_work_recall__v1" {
		return a.projectWorkRecallTool(ctx, principal, turn, scope, call.Arguments)
	}
	if call.Name == "project_runtime_catalog__v1" {
		return a.projectRuntimeCatalogTool(ctx, principal, turn, call.Arguments)
	}
	if call.Name == "project_thread_dispatch__v1" || call.Name == "project_thread_dispatch_get__v1" {
		var q ProjectThreadDispatchRequest
		if json.Unmarshal(call.Arguments, &q) != nil {
			return nil, ErrInvalid
		}
		q.WorkspaceID, q.ProjectID, q.ParentConversationID, q.SourceTurnID = turn.WorkspaceID, scope.project.ID, turn.ConversationID, turn.ID
		var result ProjectThreadDispatchOperation
		var err error
		if call.Name == "project_thread_dispatch_get__v1" {
			result, err = a.GetProjectThreadDispatch(ctx, principal, q.WorkspaceID, q.ProjectID, q.ParentConversationID, q.WorkItemID, q.OperationRevision)
		} else {
			result, err = a.DispatchProjectThread(ctx, principal, q)
		}
		if err != nil {
			if rejection, ok := dispatchZeroWriteRejection(err); ok {
				return rejection, nil
			}
			return nil, err
		}
		return json.Marshal(result)
	}
	var args projectThreadArguments
	if json.Unmarshal(call.Arguments, &args) != nil {
		return nil, ErrInvalid
	}
	switch call.Name {
	case "project_thread_delivery_get__v1", "project_thread_delivery_capture__v1":
		return a.projectThreadEvidenceTool(ctx, principal, turn, scope, call, args)
	case "project_thread_list__v1":
		return a.listProjectThreadTool(ctx, principal, turn, scope)
	case "project_thread_get__v1":
		thread, err := a.ownedProjectThread(ctx, principal, turn, scope, args.ThreadID)
		if err != nil {
			return nil, err
		}
		return a.projectThreadDetailTool(ctx, principal, turn, thread)
	case "project_thread_create__v1":
		return a.createProjectThreadTool(ctx, principal, turn, scope, call, args)
	case "project_thread_send__v1", "project_thread_review__v1":
		return a.mutateProjectThreadTool(ctx, principal, turn, scope, call, args)
	default:
		return nil, ErrInvalid
	}
}

func (a *Application) ownedProjectThread(ctx context.Context, principal iam.Principal, turn Turn, scope projectThreadScope, id string) (api.Thread, error) {
	thread, err := a.loadProjectThread(ctx, principal, turn.WorkspaceID, scope.project.ID, id)
	if err == nil && thread.ParentConversationID != turn.ConversationID {
		return thread, ErrForbidden
	}
	return thread, err
}

func (a *Application) createProjectThreadTool(ctx context.Context, principal iam.Principal, turn Turn, scope projectThreadScope, call agentruntime.RuntimeToolCall, args projectThreadArguments) (json.RawMessage, error) {
	key, err := threadToolKey(turn, call)
	if err != nil {
		return nil, err
	}
	id := "thread-" + strings.TrimPrefix(ProjectResourceID(principal.SubjectID, turn.WorkspaceID, scope.project.ID, key), "project-")
	for index, repository := range args.Repositories {
		args.Repositories[index] = strings.TrimPrefix(repository, "repositories/")
	}
	value, _ := json.Marshal(api.ThreadCreate{ParentConversationID: turn.ConversationID, Title: strings.TrimSpace(args.Title), Objective: strings.TrimSpace(args.Objective), Repositories: args.Repositories, RuntimeID: args.RuntimeID, ModelRef: normalizeDispatchModelRef(args.ModelRef)})
	return a.ProjectOperation(ctx, principal, api.Request{Operation: "project.thread.create", WorkspaceID: turn.WorkspaceID, ProjectID: scope.project.ID, ConversationID: id, TurnID: turn.ID, IdempotencyKey: key, Value: value})
}

func (a *Application) mutateProjectThreadTool(ctx context.Context, principal iam.Principal, turn Turn, scope projectThreadScope, call agentruntime.RuntimeToolCall, args projectThreadArguments) (json.RawMessage, error) {
	key, err := threadToolKey(turn, call)
	if err != nil {
		return nil, err
	}
	thread, err := a.ownedProjectThread(ctx, principal, turn, scope, args.ThreadID)
	if err != nil {
		return nil, err
	}
	if thread.State != api.ThreadActive {
		return nil, ErrConflict
	}
	if call.Name == "project_thread_send__v1" {
		return a.sendProjectThreadTool(ctx, principal, turn, thread, key, args.Text)
	}
	if args.Status == api.ThreadReviewRejected && strings.TrimSpace(args.Note) == "" {
		return nil, ErrInvalid
	}
	if args.Status == api.ThreadReviewAccepted && threadDeliveryRequiresUserReview(thread) {
		return nil, ErrForbidden
	}
	value, _ := json.Marshal(api.ThreadReview{Status: args.Status, Source: "agent_tool", Note: strings.TrimSpace(args.Note), DeliveryID: args.DeliveryID, DeliveryDigest: args.DeliveryDigest, RequirementsRevision: args.RequirementsRevision, ExecutionGeneration: args.ExecutionGeneration, ExpectedRevision: args.ExpectedRevision})
	return a.ProjectOperation(ctx, principal, api.Request{Operation: "project.thread.review", WorkspaceID: turn.WorkspaceID, ProjectID: scope.project.ID, ConversationID: thread.ID, TurnID: turn.ID, IdempotencyKey: key, Value: value})
}

func threadDeliveryRequiresUserReview(thread api.Thread) bool {
	if thread.Overview != nil && thread.Overview.LatestDelivery != nil && thread.Overview.LatestDelivery.HasRepositoryChanges != nil {
		return *thread.Overview.LatestDelivery.HasRepositoryChanges
	}
	return len(thread.Repositories) > 0
}

func (a *Application) sendProjectThreadTool(ctx context.Context, principal iam.Principal, turn Turn, thread api.Thread, key, text string) (json.RawMessage, error) {
	if thread.WorkItemID != "" {
		return nil, fmt.Errorf("%w: %w", ErrConflict, errProjectThreadManagedDispatch)
	}
	child, err := a.turns.GetConversation(ctx, principal.SubjectID, turn.WorkspaceID, thread.ID)
	if err != nil {
		return nil, err
	}
	request, err := projectThreadSubmission(turn, child.Conversation, thread, key, text)
	if err != nil {
		return nil, err
	}
	if len(child.Turns) > 0 {
		request.ModelRef = nil
	}
	accepted, err := a.SubmitTurn(ctx, principal, request)
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		ThreadID string     `json:"threadId"`
		TurnID   string     `json:"turnId"`
		Status   TurnStatus `json:"status"`
	}{thread.ID, accepted.Turn.ID, accepted.Turn.Status})
}

func projectThreadSubmission(turn Turn, child Conversation, thread api.Thread, key, text string) (SubmitTurnRequest, error) {
	if !validAgentRuntime(child.RuntimeID) || child.ID != thread.ID || child.ThreadID != thread.ID || child.ParentConversationID != turn.ConversationID || child.WorkspaceID != turn.WorkspaceID || child.UserID != turn.UserID || strings.TrimSpace(text) == "" {
		return SubmitTurnRequest{}, ErrInvalid
	}
	request := SubmitTurnRequest{
		WorkspaceID: turn.WorkspaceID, ProjectID: thread.ProjectID, ConversationID: thread.ID,
		ThreadSourceTurnID: turn.ID, Text: strings.TrimSpace(text), IdempotencyKey: key,
		ConversationType: ConversationTypeAgentSession, RuntimeID: child.RuntimeID,
		WorkMode:     WorkModeDefault,
		MCPSelection: cloneMCPSelection(turn.MCPSelection), SkillReferences: cloneSkillReferences(turn.SkillReferences),
	}
	if thread.ModelRef != nil {
		request.ModelRef = &ModelRef{GatewayID: thread.ModelRef.GatewayID, Model: thread.ModelRef.Model}
	}
	return request, nil
}
