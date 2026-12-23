package workspaceagent

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func (w *Worker) resolveWorkerQueries(ctx context.Context, turn Turn, kind ConversationType) ([]AuthorizedQueryTool, error) {
	if w.config.QueryTools == nil {
		return nil, nil
	}
	queries, err := w.config.QueryTools.ResolveForTurn(ctx, w.config.ToolAuthorizer, queryAuthorizationForTurn(turn, kind))
	if err != nil {
		return nil, err
	}
	return w.guardKnowledgeQueries(ctx, turn, queries)
}

// sessionPlatformTools 将 Bot 的查询投影与助手委托一起装配，保留提案和记忆的既有授权。
func (w *Worker) sessionPlatformTools(ctx context.Context, principal identity.Principal, tracker *designEventTracker, base []agentruntime.RuntimeTool) (TurnRuntimeTools, error) {
	turn := tracker.currentLease().Turn
	request := TurnRuntimeTools{AdditionalTools: base}
	queries, err := w.resolveWorkerQueries(ctx, turn, ConversationTypeAgentSession)
	if err != nil {
		return request, err
	}
	request.QueryTools = withoutAssistantDiagnostics(queries)
	delegate, err := w.platformAssistantTools(turn, func(eventCtx context.Context, event Event) error {
		return tracker.appendEvent(eventCtx, event.Type, event.Data)
	})
	if err != nil {
		return request, err
	}
	request.AdditionalTools = append(request.AdditionalTools, delegate...)
	if w.config.Proposals != nil {
		request.ProposalTool, err = NewAuthorizedProposalTool(w.config.Proposals, turn.ConversationID, turn.ID, turn.WorkspaceID, turn.UserID)
		if err != nil {
			return request, err
		}
	}

	return request, err
}

type assistantFallbackCapabilities struct {
	queries []AuthorizedQueryTool
	tools   []agentruntime.RuntimeTool
	prompt  string
	tracker *designEventTracker
}

func (w *Worker) fallbackAssistantCapabilities(ctx context.Context, kind ConversationType, lease Lease, queries []AuthorizedQueryTool, tracker *designEventTracker) (assistantFallbackCapabilities, error) {
	result := assistantFallbackCapabilities{queries: queries, tracker: tracker}
	if kind == ConversationTypeAssistantChat && !hasGroupInstruction(lease.Turn.Instructions) {
		principal, ok := identity.PrincipalFromContext(ctx)
		if !ok {
			return result, ErrForbidden
		}
		turn := lease.Turn
		var err error
		if w.config.AssistantOperations != nil {
			result.tools, result.prompt, err = w.config.AssistantOperations.ResolveTurnTools(ctx, principal, turn.WorkspaceID, turn.ConversationID, turn.ID)
			if err != nil {
				return result, err
			}
		}
		if result.tracker == nil {
			result.tracker = &designEventTracker{repository: w.config.Repository, lease: lease}
		}
		diagnostics, err := w.sandboxDiagnosticTools(turn, func(callCtx context.Context, event Event) error {
			return result.tracker.appendEvent(callCtx, event.Type, event.Data)
		})
		result.tools = append(result.tools, diagnostics...)
		if len(diagnostics) > 0 {
			result.prompt += "\n" + sandboxDiagnosticPrompt
		}
		return result, err
	}
	if !nativeSessionType(kind) {
		return result, nil
	}
	result.queries, result.prompt = withoutAssistantDiagnostics(queries), platformAssistantDelegationPrompt
	if result.tracker == nil {
		result.tracker = &designEventTracker{repository: w.config.Repository, lease: lease}
	}
	tools, err := w.platformAssistantTools(lease.Turn, func(ctx context.Context, event Event) error {
		return result.tracker.appendEvent(ctx, event.Type, event.Data)
	})
	result.tools = tools
	return result, err
}

func runtimeContextAndTools(detail ConversationDetail, messageID string, capacity int, request TurnRuntimeTools) ([]agentruntime.RuntimeMessage, []agentruntime.RuntimeTool, error) {
	messages, err := ContextMessages(detail, messageID, false)
	if err != nil {
		return nil, nil, &preparationError{cause: err}
	}
	tools, err := ResolveTurnRuntimeTools(request)
	return boundedRuntimeHistory(messages, capacity), tools, err
}
