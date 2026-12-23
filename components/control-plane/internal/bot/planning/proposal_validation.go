package flowplanner

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library/mcpassetpolicy"
	jsonschemavalidator "github.com/santhosh-tekuri/jsonschema/v6"
)

func compileProposalOutputSchema(raw json.RawMessage) (*jsonschemavalidator.Schema, error) {
	var document any
	if err := json.Unmarshal(raw, &document); err != nil {
		return nil, err
	}
	compiler := jsonschemavalidator.NewCompiler()
	const uri = "flowplanner-proposal.schema.json"
	if err := compiler.AddResource(uri, document); err != nil {
		return nil, err
	}
	return compiler.Compile(uri)
}

func decodeGeneratedProposal(text string, validator *jsonschemavalidator.Schema) (Proposal, error) {
	text = unwrapPlanningJSONFence(text)
	var value any
	if validator == nil || json.Unmarshal([]byte(text), &value) != nil || validator.Validate(value) != nil {
		return Proposal{}, ErrInvalidProposal
	}
	proposal, err := decodeProposal(text)
	if err != nil {
		return Proposal{}, err
	}
	if proposal.Source.Kind != SourceGenerated || proposal.Source.FlowID != "" || proposal.Source.Version != "" || proposal.Source.Digest != "" {
		return Proposal{}, ErrInvalidProposal
	}
	if err := validateCodePromotionOrder(proposal.WorkNodes); err != nil {
		return Proposal{}, err
	}
	return proposal, nil
}

// decodePlanningOutput 在解码前验证完整合同，避免协议兼容模式放宽必填字段或值域。
func decodePlanningOutput(text string, output *agentruntime.StructuredOutput, target any) error {
	text = unwrapPlanningJSONFence(text)
	validator, err := compileProposalOutputSchema(output.Schema)
	if err != nil {
		return fmt.Errorf("%w: [schema_configuration] invalid planning output schema", ErrInvalidProposal)
	}
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("%w: [empty_response] model returned no JSON text", ErrInvalidProposal)
	}
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		return planningJSONFailure(text, err)
	}
	if err := validator.Validate(value); err != nil {
		return planningSchemaFailure(validator, err)
	}
	if err := decodeStrict([]byte(text), target); err != nil {
		// Schema 已通过而 Go 解码失败意味着合同与目标类型不一致；不透传可能包含值的原始错误。
		return fmt.Errorf("%w: [typed_decode] schema-valid JSON does not match the planning output type", ErrInvalidProposal)
	}
	return nil
}

// unwrapPlanningJSONFence 仅去掉完整包裹响应的单层 json/无语言围栏。
// 不从解释文字中抽取 JSON；多代码块或截断正文仍交给严格解析器拒绝。
// 例如 ```json\n{}\n``` → {}；正文内字符串中的反引号保持原样。
func unwrapPlanningJSONFence(text string) string {
	trimmed := strings.TrimSpace(text)
	header, body, found := strings.Cut(trimmed, "\n")
	header = strings.TrimSpace(header)
	if !found || (header != "```" && !strings.EqualFold(header, "```json")) {
		return text
	}
	closing := strings.LastIndex(body, "\n")
	if closing < 0 || strings.TrimSpace(body[closing+1:]) != "```" {
		return text
	}
	return strings.TrimSpace(body[:closing])
}

func validEmployeeMCPToolPolicies(source SourceKind, worknode flowspec.WorkNode) bool {
	if len(worknode.EmployeeMCPToolPolicies) == 0 {
		return true
	}
	if source != SourceRelease || worknode.EmployeeID == "" {
		return false
	}
	selected := make(map[string]bool, len(worknode.MCP))
	for _, raw := range worknode.MCP {
		selected["mcp/"+strings.TrimPrefix(raw, "mcp/")] = true
	}
	return mcpassetpolicy.ValidateBindings(worknode.EmployeeMCPToolPolicies, selected) == nil
}

func normalizeStage(worknode flowspec.WorkNode) flowspec.WorkNode {
	worknode.ID, worknode.Title, worknode.Prompt, worknode.Model = strings.TrimSpace(worknode.ID), strings.TrimSpace(worknode.Title), strings.TrimSpace(worknode.Prompt), strings.TrimSpace(worknode.Model)
	worknode.DependsOn, worknode.Inputs, worknode.Outputs = normalizeStrings(worknode.DependsOn), normalizeStrings(worknode.Inputs), normalizeStrings(worknode.Outputs)
	worknode.OutputContracts = cloneOutputContracts(worknode.OutputContracts)
	if worknode.CompletionApproval != nil {
		approval := *worknode.CompletionApproval
		worknode.CompletionApproval = &approval
	}
	worknode.EmployeeMCPToolPolicies = mcpassetpolicy.CloneBindings(worknode.EmployeeMCPToolPolicies)
	worknode.Skills, worknode.MCP, worknode.MCPAllowedTools = normalizeStrings(worknode.Skills), normalizeStrings(worknode.MCP), flowspec.CloneMCPAllowedTools(worknode.MCPAllowedTools)
	if worknode.Template != nil {
		reference := *worknode.Template
		reference.Name, reference.Version, reference.Digest = strings.TrimSpace(reference.Name), strings.TrimSpace(reference.Version), strings.TrimSpace(reference.Digest)
		worknode.Template = &reference
	}
	return worknode
}
