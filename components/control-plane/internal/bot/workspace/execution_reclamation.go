package conversationworkspace

import (
	"context"
	"encoding/json"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type ReclamationKind string

const (
	ReclaimThread       ReclamationKind = "thread"
	ReclaimThreadSource ReclamationKind = "thread_source"
	ReclaimCoordinator  ReclamationKind = "coordinator"
)

type RegisteredTurn struct {
	RootID, RegistrationID                           string
	Kind                                             ReclamationKind
	OwnerUserID, WorkspaceID, ConversationID, TurnID string
	SourceTurnID, ParentConversationID               string
	ContinuationID                                   string
	TargetKind, TargetID                             string
	Generation                                       uint64
}

type ReclamationAuthorizer func(context.Context, RegisteredTurn) (RegisteredTurn, error)
type ReclamationRuntimeResolver func(context.Context, RegisteredTurn) (RuntimeAccess, error)

// ExecutionReclaimer 每次重验持久登记，只回收 cancelling 执行，不授予用户会话权限。
type ExecutionReclaimer struct {
	authorize ReclamationAuthorizer
	resolve   ReclamationRuntimeResolver
}

func NewExecutionReclaimer(authorize ReclamationAuthorizer, resolve ReclamationRuntimeResolver) (*ExecutionReclaimer, error) {
	if authorize == nil || resolve == nil {
		return nil, ErrInvalid
	}
	return &ExecutionReclaimer{authorize: authorize, resolve: resolve}, nil
}

func (r *ExecutionReclaimer) InspectRegisteredTurn(ctx context.Context, ref RegisteredTurn) (api.TurnExecution, error) {
	var value api.TurnExecution
	if err := r.request(ctx, ref, api.OperationTurnExecutionGet, 0, &value); err != nil {
		return value, err
	}
	if value.UserID != ref.OwnerUserID || value.WorkspaceID != ref.WorkspaceID || value.ConversationID != ref.ConversationID || value.TurnID != ref.TurnID || value.RuntimeGeneration != ref.Generation {
		return api.TurnExecution{}, ErrUnavailable
	}
	if ref.Kind == ReclaimThread && !matchesRegisteredThread(value, ref) {
		return api.TurnExecution{}, ErrUnavailable
	}
	return value, nil
}

func matchesRegisteredThread(value api.TurnExecution, ref RegisteredTurn) bool {
	return value.ThreadID == ref.ConversationID && value.ParentConversationID == ref.ParentConversationID && value.ThreadSourceTurnID == ref.SourceTurnID
}

func (r *ExecutionReclaimer) CancelRegisteredTurn(ctx context.Context, ref RegisteredTurn, revision uint64) error {
	return r.request(ctx, ref, "cancel", revision, nil)
}

func (r *ExecutionReclaimer) WaitRegisteredTurnStopped(ctx context.Context, ref RegisteredTurn) (api.TurnStopped, error) {
	var value api.TurnStopped
	if err := r.request(ctx, ref, api.OperationTurnWaitStopped, 0, &value); err != nil {
		return value, err
	}
	if !value.Stopped || value.WorkspaceID != ref.WorkspaceID || value.ConversationID != ref.ConversationID || value.TurnID != ref.TurnID || value.RuntimeGeneration != ref.Generation {
		return api.TurnStopped{}, ErrUnavailable
	}
	return value, nil
}

func (r *ExecutionReclaimer) request(ctx context.Context, ref RegisteredTurn, operation string, revision uint64, out any) error {
	if operation != api.OperationTurnExecutionGet && operation != "cancel" && operation != api.OperationTurnWaitStopped {
		return ErrForbidden
	}
	binding, access, err := r.authorizedRuntime(ctx, ref)
	if err != nil {
		return err
	}
	response, err := callReclamationRuntime(ctx, access, binding, api.Request{Operation: operation, WorkspaceID: binding.WorkspaceID, ConversationID: binding.ConversationID, TurnID: binding.TurnID, ExpectedRevision: revision})
	if err != nil {
		return err
	}
	if err = reclamationResponseError(response.Error); err != nil {
		return err
	}
	if out != nil && json.Unmarshal(response.Data, out) != nil {
		return ErrUnavailable
	}
	return nil
}

func (r *ExecutionReclaimer) authorizedRuntime(ctx context.Context, ref RegisteredTurn) (RegisteredTurn, RuntimeAccess, error) {
	binding, err := r.authorize(ctx, ref)
	if err != nil {
		return RegisteredTurn{}, RuntimeAccess{}, err
	}
	if binding != ref || binding.Generation == 0 {
		return RegisteredTurn{}, RuntimeAccess{}, ErrForbidden
	}
	access, err := r.resolve(ctx, binding)
	if err != nil {
		return RegisteredTurn{}, RuntimeAccess{}, err
	}
	if access.Generation != binding.Generation {
		return RegisteredTurn{}, RuntimeAccess{}, ErrUnavailable
	}
	return binding, access, nil
}

func reclamationResponseError(code string) error {
	switch code {
	case "":
		return nil
	case "not_found":
		return ErrNotFound
	case "forbidden":
		return ErrForbidden
	case "conflict":
		return ErrConflict
	default:
		return ErrUnavailable
	}
}
