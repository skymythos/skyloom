package conversationworkspace

import (
	"context"
	"encoding/json"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// ReclaimDispatchSources 只允许受持久停止证明约束的来源查询和关闭。
func (r *ExecutionReclaimer) ReclaimDispatchSources(ctx context.Context, ref RegisteredTurn, authority api.ProjectDispatchAuthority) ([]string, error) {
	var sources []string
	if err := r.dispatchStopRequest(ctx, ref, authority, api.DispatchSources, &sources); err != nil {
		return nil, err
	}
	return sources, nil
}

func (r *ExecutionReclaimer) ReclaimDispatchSource(ctx context.Context, ref RegisteredTurn, authority api.ProjectDispatchAuthority) error {
	if ref.SourceTurnID == "" {
		return ErrForbidden
	}
	return r.dispatchStopRequest(ctx, ref, authority, api.DispatchStopSource, nil)
}

func (r *ExecutionReclaimer) dispatchStopRequest(ctx context.Context, ref RegisteredTurn, authority api.ProjectDispatchAuthority, operation string, out any) error {
	if !dispatchReclamationScopeMatches(ref, authority) {
		return ErrForbidden
	}
	binding, access, err := r.authorizedRuntime(ctx, ref)
	if err != nil {
		return err
	}
	value, err := json.Marshal(api.ProjectDispatchCommand{Authority: authority, SourceTurnID: binding.SourceTurnID})
	if err != nil {
		return ErrInvalid
	}
	response, err := callReclamationRuntime(ctx, access, binding, api.Request{Operation: operation, WorkspaceID: binding.WorkspaceID, ProjectID: authority.ProjectID, ConversationID: binding.ConversationID, Value: value})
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

func dispatchReclamationScopeMatches(ref RegisteredTurn, authority api.ProjectDispatchAuthority) bool {
	return ref.Kind == ReclaimCoordinator && authority.Epoch != 0 && authority.UserID == ref.OwnerUserID && authority.WorkspaceID == ref.WorkspaceID && authority.ParentConversationID == ref.ConversationID
}
