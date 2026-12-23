package workspaceagent

import (
	"context"
	"encoding/json"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// executeTurnTool 为项目查询与知识文档共用主体和轮次边界；资源权限仍由各领域服务核对。
// 例如已结束的 Turn 即使保留工具实例也返回拒绝，不产生查询或写入。
func (w *Worker) executeTurnTool(ctx context.Context, principal iam.Principal, turn Turn, tools map[string]agentruntime.RuntimeTool, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tool, ok := tools[call.Name]
	if !ok || call.WorkspaceID != turn.WorkspaceID || call.TurnID != turn.ID {
		return nil, ErrForbidden
	}
	current, err := w.currentTurnToolPrincipal(ctx, principal, turn)
	if err != nil {
		return nil, err
	}
	ctx = iam.WithPrincipal(ctx, current)
	return tool.Execute(ctx, call)
}

func (w *Worker) currentTurnToolPrincipal(ctx context.Context, principal iam.Principal, turn Turn) (iam.Principal, error) {
	current, err := w.currentToolPrincipal(ctx, principal, turn.WorkspaceID)
	if err != nil {
		return iam.Principal{}, err
	}
	ctx = iam.WithPrincipal(ctx, current)
	detail, err := w.config.Repository.GetConversation(ctx, principal.SubjectID, turn.WorkspaceID, turn.ConversationID)
	if err != nil {
		return iam.Principal{}, err
	}
	for _, active := range detail.Turns {
		if active.ID == turn.ID && active.Status == TurnRunning {
			return current, nil
		}
	}
	return iam.Principal{}, agentruntime.ErrRuntimeToolInvocation
}

func (w *Worker) currentToolPrincipal(ctx context.Context, principal iam.Principal, workspace string) (iam.Principal, error) {
	current, err := w.config.Principals.ResolveActivePrincipal(ctx, principal.SubjectID)
	if err != nil || principalAuthorizationFingerprint(current) != principalAuthorizationFingerprint(principal) || !current.CanAccessWorkspace(workspace) {
		return iam.Principal{}, ErrForbidden
	}
	return current, nil
}
