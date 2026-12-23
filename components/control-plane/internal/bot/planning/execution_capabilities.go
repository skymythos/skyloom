package flowplanner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

// bindAndValidateExecutionCapabilities 绑定未指定运行时的节点并校验已选执行端。
// 输入是经过授权的单个 Profile 快照；输出只修改节点的空运行时名称。
// 例如云端显式 pi 且快照支持 pi 时保留 pi；本机只有 claude 时拒绝 codex。
func bindAndValidateExecutionCapabilities(node *flowspec.WorkNode, capabilities *executionmanifest.ExecutionCapabilitySnapshot) error {
	if capabilities == nil {
		return nil
	}
	var failures []error
	add := func(rule, path string, err error) {
		failures = append(failures, candidateError(rule, node.ID, path, err))
	}
	if node.Model != capabilities.Profile.ID {
		add("capability.profile", "/worknodes/model", fmt.Errorf("worknode %s model profile %q does not match selected profile %q", node.ID, node.Model, capabilities.Profile.ID))
	}
	if node.AgentRuntime.Name == "" {
		node.AgentRuntime.Name = capabilities.Profile.RuntimeID
	}
	if !supportsRuntime(capabilities, node.AgentRuntime.Name) {
		add("capability.runtime", "/worknodes/agentRuntime", fmt.Errorf("worknode %s runtime %q is unavailable on execution target", node.ID, node.AgentRuntime.Name))
	}
	for _, need := range []struct {
		required          bool
		state, name, path string
	}{
		{len(node.Skills) > 0, capabilities.Features.Skills, "Skills", "/worknodes/skills"},
		{len(node.MCP) > 0, capabilities.Features.MCP, "MCP", "/worknodes/mcp"},
		{len(node.Subagents) > 0 || node.AgentRuntime.Settings.SubagentsEnabled, capabilities.Features.Subagents, "subagents", "/worknodes/subagents"},
	} {
		if need.required && need.state != executionmanifest.CapabilitySupported {
			add("capability.unsupported", need.path, fmt.Errorf("worknode %s requires unavailable %s", node.ID, need.name))
		}
	}
	for _, variable := range node.Environment {
		if variable.ValueFromSystemEnv != "" && capabilities.Features.SystemEnvironment != executionmanifest.CapabilitySupported {
			add("capability.system_environment", "/worknodes/environment", fmt.Errorf("worknode %s requires unavailable system environment", node.ID))
			break
		}
	}
	return errors.Join(failures...)
}

// validateProposalTemplateCapabilities 精确读取模板的真实执行字段并写回其 runtime。
// 模板引用本身不包含 Skill/MCP 等要求，因此不能仅校验 Proposal 中可见的字段。
func validateProposalTemplateCapabilities(ctx context.Context, request Request, session PlanningToolSession, proposal *Proposal) error {
	capabilities := request.Policy.ExecutionCapabilities
	if capabilities == nil {
		return nil
	}
	contents := map[string]json.RawMessage{}
	for index := range proposal.WorkNodes {
		node := &proposal.WorkNodes[index]
		if node.Template == nil {
			continue
		}
		reference := PlanningAssetReference{Kind: PlanningAssetWorkNode, Name: node.Template.Name, Version: node.Template.Version, Digest: node.Template.Digest}
		content, ok := contents[planningAssetKey(reference)]
		if !ok {
			raw, err := invokePlanningTool(ctx, request, session, PlanningToolWorkNodeGet, map[string]string{"name": reference.Name, "version": reference.Version, "digest": reference.Digest})
			if err != nil {
				return fmt.Errorf("read worknode template %s: %w", reference.Name, err)
			}
			var detail struct {
				Reference PlanningAssetReference `json:"reference"`
				Content   json.RawMessage        `json:"content"`
			}
			if json.Unmarshal(raw, &detail) != nil || detail.Reference != reference || len(detail.Content) == 0 {
				return fmt.Errorf("worknode template %s exact content is unavailable", reference.Name)
			}
			content = detail.Content
			contents[planningAssetKey(reference)] = content
		}
		var template flowspec.WorkNode
		if json.Unmarshal(content, &template) != nil {
			return fmt.Errorf("worknode template %s content is invalid", reference.Name)
		}
		template.ID = node.ID
		// 发布模板的 Model 是原作者使用的 profile；本任务冻结的 Model 已由当前选择绑定。
		template.Model = node.Model
		if err := bindAndValidateExecutionCapabilities(&template, capabilities); err != nil {
			return fmt.Errorf("worknode template %s: %w", reference.Name, err)
		}
		if node.AgentRuntime.Name != "" && node.AgentRuntime.Name != template.AgentRuntime.Name {
			return fmt.Errorf("worknode %s runtime differs from template %s", node.ID, reference.Name)
		}
		node.AgentRuntime.Name = template.AgentRuntime.Name
	}
	return nil
}

// filterFlowCandidates 先通过授权会话读取精确 Release，再把无法确认可执行的候选移出匹配输入。
// 目录/工具失败会中止规划；确定不兼容和预算不足分别记录具体原因，不能混同。
func filterFlowCandidates(ctx context.Context, request Request, matching *flowMatchSession, assets PlanningToolSession, summaries []json.RawMessage) (json.RawMessage, []FlowAssessment, error) {
	compatible := make([]json.RawMessage, 0, len(summaries))
	excluded := make([]FlowAssessment, 0)
	for _, summary := range summaries {
		var candidate struct {
			Reference PlanningAssetReference `json:"reference"`
		}
		if json.Unmarshal(summary, &candidate) != nil || !validFlowMatchReference(candidate.Reference) {
			return nil, nil, stageFailure("invalid Flow candidate reference")
		}
		reference := candidate.Reference
		if budget, ok := assets.(*planningBudgetSession); ok && !budget.unlimited && budget.remaining() <= 3 {
			excluded = append(excluded, FlowAssessment{Reference: reference, Suitable: false, Reason: "Execution capability screening was not completed: insufficient planning tool budget"})
			continue
		}
		if _, err := invokePlanningTool(ctx, request, matching, PlanningToolFlowGet, map[string]string{"name": reference.Name, "version": reference.Version, "digest": reference.Digest}); err != nil {
			return nil, nil, err
		}
		content, ok := matching.SelectedFlow(reference)
		if !ok {
			return nil, nil, stageFailure("missing exact Flow candidate content")
		}
		reason, err := flowCandidateIncompatibility(ctx, request, assets, content)
		if err != nil {
			return nil, nil, err
		}
		if reason != "" {
			excluded = append(excluded, FlowAssessment{Reference: reference, Suitable: false, Reason: reason})
			continue
		}
		compatible = append(compatible, summary)
	}
	raw, err := json.Marshal(compatible)
	return raw, excluded, err
}

func flowCandidateIncompatibility(ctx context.Context, request Request, session PlanningToolSession, content json.RawMessage) (string, error) {
	var flow struct {
		WorkNodes []flowspec.WorkNode `json:"worknodes"`
	}
	if json.Unmarshal(content, &flow) != nil || len(flow.WorkNodes) == 0 {
		return "Flow content has no valid WorkNodes", nil
	}
	proposal := Proposal{WorkNodes: flow.WorkNodes}
	if budget, ok := session.(*planningBudgetSession); ok && !budget.unlimited {
		uniqueTemplates := map[string]bool{}
		for _, node := range proposal.WorkNodes {
			if node.Template != nil {
				ref := PlanningAssetReference{Kind: PlanningAssetWorkNode, Name: node.Template.Name, Version: node.Template.Version, Digest: node.Template.Digest}
				uniqueTemplates[planningAssetKey(ref)] = true
			}
		}
		if budget.remaining() < len(uniqueTemplates)+3 {
			return "Execution capability screening was not completed: Flow templates exceed the remaining planning tool budget", nil
		}
	}
	for index := range proposal.WorkNodes {
		node := &proposal.WorkNodes[index]
		// 复用时节点 Model 由当前任务所选 Profile 绑定；发布合同中的 runtime 保持原值。
		node.Model = request.Policy.ExecutionCapabilities.Profile.ID
		if node.Template != nil && node.AgentRuntime.Name == "" {
			continue // 由精确模板内容决定显式 runtime。
		}
		if err := bindAndValidateExecutionCapabilities(node, request.Policy.ExecutionCapabilities); err != nil {
			return err.Error(), nil
		}
	}
	if err := validateProposalTemplateCapabilities(ctx, request, session, &proposal); err != nil {
		if errors.Is(err, ErrPlanningFailed) {
			return "", err
		}
		return err.Error(), nil
	}
	for index := range proposal.WorkNodes {
		if err := bindAndValidateExecutionCapabilities(&proposal.WorkNodes[index], request.Policy.ExecutionCapabilities); err != nil {
			return err.Error(), nil
		}
	}
	return "", nil
}

func supportsRuntime(capabilities *executionmanifest.ExecutionCapabilitySnapshot, runtimeID string) bool {
	if runtimeID == capabilities.Profile.RuntimeID {
		return true
	}
	if capabilities.TargetKind == executionmanifest.ExecutionTargetMachine {
		return false
	}
	return contains(capabilities.Profile.SupportedRuntimeIDs, runtimeID)
}
