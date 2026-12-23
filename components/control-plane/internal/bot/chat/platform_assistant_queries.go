package workspaceagent

import (
	"context"
	"encoding/json"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func withoutAssistantDiagnostics(queries []AuthorizedQueryTool) []AuthorizedQueryTool {
	filtered := make([]AuthorizedQueryTool, 0, len(queries))
	for _, query := range queries {
		name := query.Definition().Name
		if name != AssistantPageResourceToolName && name != AssistantTaskLogsToolName {
			filtered = append(filtered, query)
		}
	}
	return filtered
}

func (a *Application) assistantDelegationTools(ctx context.Context, principal identity.Principal, request PlatformAssistantDelegationRequest, target *agentbotv1.PlatformAssistantTarget) ([]agentruntime.RuntimeTool, error) {
	if a.sidecar.QueryTools == nil {
		return nil, ErrCapabilityUnavailable
	}
	queries, err := a.sidecar.QueryTools.ResolveForTurn(ctx, a.sidecar.ToolAuthorizer, QueryToolAuthorizationRequest{TurnID: request.Receipt.DelegationID, WorkspaceID: request.WorkspaceID})
	if err != nil {
		return nil, err
	}
	tools, err := ResolveTurnRuntimeTools(TurnRuntimeTools{QueryTools: queries})
	if err != nil {
		return nil, err
	}
	return a.bindAssistantDelegationQueries(ctx, principal, request, target, tools)
}

func (a *Application) bindAssistantDelegationQueries(ctx context.Context, principal identity.Principal, request PlatformAssistantDelegationRequest, target *agentbotv1.PlatformAssistantTarget, tools []agentruntime.RuntimeTool) ([]agentruntime.RuntimeTool, error) {
	definitions := make([]agentruntime.RuntimeToolDefinition, 0, len(tools))
	byName := map[string]agentruntime.RuntimeTool{}
	for _, tool := range tools {
		definition := tool.Definition()
		definitions = append(definitions, definition)
		byName[definition.ProviderName()] = tool
	}
	return agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(callCtx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		if ctx.Err() != nil || call.WorkspaceID != request.WorkspaceID || call.TurnID != request.Receipt.DelegationID {
			return nil, ErrForbidden
		}
		if _, err := a.authorizeAssistantDelegation(callCtx, principal, request); err != nil {
			return nil, err
		}
		tool, ok := byName[call.Name]
		if !ok || !assistantQueryMatchesTarget(call, target) {
			return nil, ErrForbidden
		}
		return tool.Execute(identity.WithPrincipal(callCtx, principal), call)
	}))
}

func assistantQueryMatchesTarget(call agentruntime.RuntimeToolCall, target *agentbotv1.PlatformAssistantTarget) bool {
	if target == nil {
		return true
	}
	var input struct {
		Kind, ID, TaskID, WorkNodeID string
		Attempt, Generation          int
	}
	if json.Unmarshal(call.Arguments, &input) != nil {
		return false
	}
	switch call.Name {
	case AssistantPageResourceToolName + "__v1":
		return input.Kind == target.Kind && input.ID == target.ID
	case AssistantTaskLogsToolName + "__v1":
		return assistantLogsMatchTarget(target, input.TaskID, input.WorkNodeID, input.Attempt, input.Generation)
	default:
		return true
	}
}

func assistantLogsMatchTarget(target *agentbotv1.PlatformAssistantTarget, taskID, nodeID string, attempt, generation int) bool {
	if target.Kind != "task" || taskID != target.ID {
		return false
	}
	return (target.WorkNodeID == "" || nodeID == target.WorkNodeID) && (target.Attempt == 0 || attempt == target.Attempt) && (target.Generation == 0 || generation == target.Generation)
}
