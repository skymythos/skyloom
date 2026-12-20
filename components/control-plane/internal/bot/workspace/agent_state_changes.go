package conversationworkspace

import (
	"context"
	"encoding/json"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// validateStateResponse 在长等待返回后重新校验主体、权限和运行代次。
// generation=7 的 watch 即使成功返回，也不能在当前 generation=8 时使旧数据复活。
func (c *AgentConversationClient) validateStateResponse(ctx context.Context, user string, request api.Request, generation uint64, response api.Response) error {
	if err := c.revalidateWatchAccess(ctx, user, request, generation); err != nil {
		return err
	}
	if request.Operation == api.OperationEventsWatch || response.Error != "" {
		return nil
	}
	var snapshot api.StateChangeSnapshot
	if json.Unmarshal(response.Data, &snapshot) != nil || snapshot.RuntimeGeneration != generation || snapshot.WorkspaceID != request.WorkspaceID || snapshot.SourceEpoch == "" {
		return ErrUnavailable
	}
	return nil
}

func (c *AgentConversationClient) revalidateWatchAccess(ctx context.Context, user string, request api.Request, generation uint64) error {
	principal, err := c.ResolvePrincipal(ctx, user)
	if err != nil || principal.SubjectID != user || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return ErrForbidden
	}
	current, err := c.service.scopedRuntime(ctx, principal, request)
	defer current.release()
	if err != nil || current.Generation != generation {
		return ErrUnavailable
	}
	if c.service.guard != nil {
		if err := c.service.guard.ValidateConversation(ctx, principal, request); err != nil {
			return err
		}
	}
	return nil
}
