package workspaceagent

import (
	"encoding/json"
	"errors"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
)

// workflowCreationFailure 将配置缺失返回给 Agent，保留同一提案供配置后继续。
// 尚未受理 Task 时不能返回 taskId；服务故障仍按原错误合同传播。
func workflowCreationFailure(turn Turn, proposal ActionProposal, err error) (json.RawMessage, error) {
	var required *taskcontract.TaskCredentialsRequiredError
	if !errors.As(err, &required) {
		return nil, err
	}
	target, targetErr := workflowProposalTarget(proposal)
	if targetErr != nil {
		return nil, targetErr
	}
	return json.Marshal(struct {
		ProposalID        string                               `json:"proposalId"`
		Status            string                               `json:"status"`
		Code              string                               `json:"code"`
		Message           string                               `json:"message"`
		Missing           []taskcontract.CredentialRequirement `json:"missing"`
		ConfigurationLink string                               `json:"configurationLink"`
		ExecutionTarget   taskcontract.ExecutionTarget         `json:"executionTarget"`
	}{proposal.ID, "requires_configuration", "task.credentials_required", required.Error(), required.Missing, required.ConfigurationLink, target})
}

const workflowConfigurationOutputSchema = `{"type":"object","required":["proposalId","status","code","message","missing","configurationLink","executionTarget"],"properties":{"proposalId":{"type":"string"},"status":{"const":"requires_configuration"},"code":{"const":"task.credentials_required"},"message":{"type":"string"},"missing":{"type":"array","minItems":1,"items":{"type":"object","required":["kind","message"],"properties":{"kind":{"enum":["llm","git"]},"gatewayId":{"type":"string"},"model":{"type":"string"},"message":{"type":"string"}},"additionalProperties":false}},"configurationLink":{"type":"string"},"executionTarget":{"type":"object"}},"additionalProperties":false}`
