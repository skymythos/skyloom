package workspaceagent

import (
	"context"
	"encoding/json"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

// AgentToolPolicy 只约束 Agent 工具投影，不改变业务页面和资源 API 的权限。
// false 表示不开放；读取策略失败必须返回 error，不能降级为开放。
type AgentToolPolicy interface {
	AllowTool(context.Context, string) (bool, error)
}

func (r *QueryToolRegistry) UseToolPolicy(policy AgentToolPolicy) { r.toolPolicy = policy }

func (a *Application) UseToolPolicy(policy AgentToolPolicy) { a.toolPolicy = policy }

func allowedAgentTool(ctx context.Context, policy AgentToolPolicy, name string) (bool, error) {
	if policy == nil {
		return true, nil
	}
	return policy.AllowTool(ctx, name)
}

// gateRuntimeTools 在发现时隐藏未开放工具，在真正执行时重新读取策略。
func gateRuntimeTools(ctx context.Context, policy AgentToolPolicy, tools []agentruntime.RuntimeTool, prompt string) ([]agentruntime.RuntimeTool, string, error) {
	if policy == nil {
		return tools, prompt, nil
	}
	definitions := make([]agentruntime.RuntimeToolDefinition, 0, len(tools))
	byName := make(map[string]agentruntime.RuntimeTool, len(tools))
	for _, tool := range tools {
		definition := tool.Definition()
		allowed, err := policy.AllowTool(ctx, definition.ProviderName())
		if err != nil {
			return nil, "", err
		}
		if allowed {
			definitions = append(definitions, definition)
			byName[definition.ProviderName()] = tool
		}
	}
	if len(definitions) != len(tools) {
		// 原提示包含全部工具名称；收窄后只让实际工具声明指导模型。
		prompt = ""
	}
	wrapped, err := agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(callCtx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		allowed, policyErr := policy.AllowTool(callCtx, call.Name)
		if policyErr != nil {
			return nil, policyErr
		}
		tool, exists := byName[call.Name]
		if !allowed || !exists {
			return nil, ErrForbidden
		}
		return tool.Execute(callCtx, call)
	}))
	return wrapped, prompt, err
}

func (r *QueryToolRegistry) gateQueries(ctx context.Context, tools []AuthorizedQueryTool) ([]AuthorizedQueryTool, error) {
	result := make([]AuthorizedQueryTool, 0, len(tools))
	for _, tool := range tools {
		allowed, err := allowedAgentTool(ctx, r.toolPolicy, tool.definition.ProviderName())
		if err != nil {
			return nil, err
		}
		if !allowed {
			continue
		}
		original := tool
		tool.executor = QueryToolExecutorFunc(func(callCtx context.Context, call QueryToolCall) (json.RawMessage, error) {
			allowed, policyErr := allowedAgentTool(callCtx, r.toolPolicy, original.definition.ProviderName())
			if policyErr != nil {
				return nil, policyErr
			}
			if !allowed {
				return nil, ErrQueryToolAuthorization
			}
			return original.ExecuteQuery(callCtx, call)
		})
		result = append(result, tool)
	}
	return result, nil
}
