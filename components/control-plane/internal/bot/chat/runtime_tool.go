package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

// TurnRuntimeTools 汇集业务侧已授权的查询、提案及记忆工具，不进入 Runtime 合同。
type TurnRuntimeTools struct {
	QueryTools      []AuthorizedQueryTool
	ProposalTool    *AuthorizedProposalTool
	AdditionalTools []agentruntime.RuntimeTool
}

// ResolveTurnRuntimeTools 将 Chat 工具投影成中立工具合同，保留每次调用的授权检查。
// 例如开发机提案工具仅返回待提交表单；非法工具定义会在模型调用前返回错误。
func ResolveTurnRuntimeTools(request TurnRuntimeTools) ([]agentruntime.RuntimeTool, error) {
	definitions := make([]agentruntime.RuntimeToolDefinition, 0, len(request.QueryTools)+len(request.AdditionalTools)+2)
	executors := make(map[string]agentruntime.RuntimeToolExecutor, len(request.QueryTools)+len(request.AdditionalTools)+2)
	for _, query := range request.QueryTools {
		definition := query.Definition()
		runtimeDefinition := agentruntime.RuntimeToolDefinition{
			Kind: agentruntime.RuntimeToolQuery, Name: definition.Name, Version: definition.Version,
			Description: definition.Description, InputSchema: definition.InputSchema, OutputSchema: definition.OutputSchema,
			Timeout: definition.Timeout, MaxOutputBytes: definition.MaxOutputBytes,
		}
		providerName := runtimeDefinition.ProviderName()
		query := query
		definitions = append(definitions, runtimeDefinition)
		executors[providerName] = agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
			return query.ExecuteQuery(ctx, QueryToolCall{TurnID: call.TurnID, WorkspaceID: call.WorkspaceID, Name: definition.Name, Version: definition.Version, Arguments: call.Arguments})
		})
	}
	for _, form := range proposalFormTools(request.ProposalTool) {
		definitions = append(definitions, form.definition)
		executors[form.definition.ProviderName()] = form.executor
	}

	for _, additional := range request.AdditionalTools {
		definition := additional.Definition()
		providerName := definition.ProviderName()
		tool := additional
		definitions = append(definitions, definition)
		executors[providerName] = agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
			return tool.Execute(ctx, call)
		})
	}
	return agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		executor := executors[call.Name]
		if executor == nil {
			return nil, agentruntime.ErrRuntimeToolInvocation
		}
		return executor.ExecuteRuntimeTool(ctx, call)
	}))
}

type proposalFormTool struct {
	definition agentruntime.RuntimeToolDefinition
	executor   agentruntime.RuntimeToolExecutor
}

// proposalFormTools 列出助手可准备的待确认表单；每个工具只保存提案，提交由用户完成。
func proposalFormTools(tool *AuthorizedProposalTool) []proposalFormTool {
	if tool == nil {
		return nil
	}
	return []proposalFormTool{
		{proposalRuntimeToolDefinition(), proposalFormExecutor(tool.Propose, func(input ProposalTaskInput) bool { return filled(input.Summary, input.Name) })},
		{employeeProposalRuntimeToolDefinition(), proposalFormExecutor(tool.ProposeEmployee, func(input ProposalEmployeeInput) bool { return filled(input.Summary, input.Name) })},
	}
}

// proposalFormExecutor 把一个"只保存待确认表单"的提案方法包装成运行时工具执行器；
// 它只返回 action_form 引用，不会执行任何平台命令。
func proposalFormExecutor[Input any](propose func(context.Context, Input) (ActionProposal, error), valid func(Input) bool) agentruntime.RuntimeToolExecutor {
	return agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		var input Input
		if json.Unmarshal(call.Arguments, &input) != nil || !valid(input) {
			return nil, agentruntime.ErrInvalidRuntimeTool
		}
		proposal, err := propose(ctx, input)
		if err != nil {
			if errors.Is(err, ErrInvalid) {
				return nil, agentruntime.ErrRuntimeToolInvalidArguments
			}
			return nil, err
		}
		return json.Marshal(map[string]any{"type": "action_form", "actionType": string(proposal.Kind), "proposalId": proposal.ID, "status": proposal.Status, "summary": proposal.Summary})
	})
}

func filled(values ...string) bool {
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			return false
		}
	}
	return true
}

func proposalRuntimeToolDefinition() agentruntime.RuntimeToolDefinition {
	return agentruntime.RuntimeToolDefinition{
		Kind: agentruntime.RuntimeToolProposal, Name: "prepare_development_environment_create", Version: "v1",
		Description:  "Prepare an editable Development Environment creation form in the Conversation Workspace. This never creates a Development Environment; only the user can submit the form through the platform OpenAPI.",
		InputSchema:  json.RawMessage(`{"type":"object","required":["summary","name"],"properties":{"summary":{"type":"string","minLength":1,"maxLength":1000},"name":{"type":"string","minLength":1,"maxLength":63},"size":{"type":"string","maxLength":64},"imageTemplateId":{"type":"string","maxLength":128}},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object","required":["type","actionType","proposalId","status","summary"],"properties":{"type":{"const":"action_form"},"actionType":{"const":"development_environment.create"},"proposalId":{"type":"string"},"status":{"type":"string"},"summary":{"type":"string"}},"additionalProperties":false}`),
		Timeout:      30 * time.Second, MaxOutputBytes: 64 << 10,
	}
}

func employeeProposalRuntimeToolDefinition() agentruntime.RuntimeToolDefinition {
	return agentruntime.RuntimeToolDefinition{
		Kind: agentruntime.RuntimeToolProposal, Name: "prepare_employee_create", Version: "v1",
		Description:  "Prepare editable Employee (Agent) creation suggestions with the name, description, working instructions and optional capability references. Use this for an explicit Employee creation request, including changes to the current creation form. First combine relevant keywords in employee_capability_search without kind to search the live directory once. Follow its nextStep and guidance: empty or unrelated results mean proceed with this form without adding capabilityRefs; optional capabilities must not block drafting. Verify only relevant selected entries with employee_capability_get, including published Employees' selectable references. Include only exact name/version/sha256 digest and optional assetId returned by these tools; never invent them. Omit capabilityRefs when nothing suitable matches or the user declines; preserve existing form selections. Do not keep searching synonyms, testing unrelated keywords or enumerating kinds before preparing the form. Field authoring does not trigger capability matching. On the Employee creation page, suggestions fill the existing form; the user chooses the model and scope and submits the page to save. A resourceKind=employee_draft receipt only means suggestions were applied to a local form, not that an Employee was created or saved. When the current message contains authoring, follow its field drafting protocol instead: return the requested field in a fusion-field-draft block without calling this tool.",
		InputSchema:  json.RawMessage(`{"type":"object","required":["summary","name"],"properties":{"summary":{"type":"string","minLength":1,"maxLength":1000},"name":{"type":"string","minLength":1,"maxLength":80},"description":{"type":"string","maxLength":500},"instructions":{"type":"string","maxLength":` + strconv.Itoa(employeeInstructionsMaxRunes) + `},"capabilityRefs":{"type":"array","maxItems":32,"items":{"type":"object","required":["kind","name","version","digest"],"properties":{"kind":{"type":"string","enum":["skill","mcp"]},"name":{"type":"string","minLength":1,"maxLength":128},"version":{"type":"string","minLength":1,"maxLength":128},"digest":{"type":"string","pattern":"^(?:[Ss][Hh][Aa]256:)?[0-9a-fA-F]{64}$"},"assetId":{"type":"string","maxLength":256}},"additionalProperties":false}}},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object","required":["type","actionType","proposalId","status","summary"],"properties":{"type":{"const":"action_form"},"actionType":{"const":"employee.create"},"proposalId":{"type":"string"},"status":{"type":"string"},"summary":{"type":"string"}},"additionalProperties":false}`),
		Timeout:      30 * time.Second, MaxOutputBytes: 64 << 10,
	}
}
