package workspaceagent

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func (w *Worker) resolveConversationTools(ctx context.Context, principal iam.Principal, turn Turn) ([]agentruntime.RuntimeTool, string, error) {
	tools, prompt, err := w.resolveProjectTools(ctx, principal, turn)
	if err != nil {
		return nil, "", err
	}
	knowledge, knowledgePrompt, err := w.resolveKnowledgeTools(ctx, principal, turn)
	if err != nil {
		return nil, "", err
	}
	tools = append(tools, knowledge...)
	return tools, strings.TrimSpace(prompt + "\n" + knowledgePrompt), nil
}

// resolveKnowledgeTools 在本地 CLI、开发机与内置 Runtime 共用装配，逐次重查权限与活动轮次。
// 撤销成员权限或结束 Turn 后，已缓存的 MCP 工具不能继续写入。
func (w *Worker) resolveKnowledgeTools(ctx context.Context, principal iam.Principal, turn Turn) ([]agentruntime.RuntimeTool, string, error) {
	if w.config.KnowledgeTools == nil {
		return nil, "", nil
	}
	tools, prompt, err := w.config.KnowledgeTools.ResolveKnowledgeTools(ctx, principal, turn)
	if err != nil {
		return nil, "", err
	}
	definitions := make([]agentruntime.RuntimeToolDefinition, 0, len(tools))
	byName := make(map[string]agentruntime.RuntimeTool, len(tools))
	for _, tool := range tools {
		definition := tool.Definition()
		definitions = append(definitions, definition)
		byName[definition.ProviderName()] = tool
	}
	wrapped, err := agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(callCtx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return w.executeTurnTool(callCtx, principal, turn, byName, call)
	}))
	return wrapped, prompt, err
}

func defaultWorkerModelCalls(config WorkerConfig) int {
	if config.NativeInteractions || config.QueryTools != nil || config.DesignTools != nil || config.CollaborationTools != nil || config.KnowledgeTools != nil || config.LarkCLI != nil {
		return 16
	}
	return 1
}
