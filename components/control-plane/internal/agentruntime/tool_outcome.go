package agentruntime

import (
	"encoding/json"
	"strings"
)

const (
	NativeAskUserTool    = "skymythos_ask_user__v1"
	NativePlanTool       = "skymythos_plan_update__v1"
	NativePlanFinishTool = "skymythos_plan_finish__v1"
)

// NativeQuestionText 只识别平台保留工具名。普通工具返回同形 JSON 不会结束推理。
// 纯文本使不渲染原生问题的渠道仍能看到问题和建议答案。
func NativeQuestionText(name string, output json.RawMessage) (string, bool) {
	if name != NativeAskUserTool {
		return "", false
	}
	var result struct {
		Status   string         `json:"status"`
		Question NativeQuestion `json:"question"`
	}
	if json.Unmarshal(output, &result) != nil || result.Status != "awaiting_user" || result.Question.ID == "" || strings.TrimSpace(result.Question.Message) == "" {
		return "", false
	}
	text := result.Question.Message
	for _, option := range result.Question.Options {
		text += "\n- " + option
	}
	return text, true
}

// NativePlanFinishText 只认可保留工具的结构化停止结果，普通工具不能伪造。
func NativePlanFinishText(name string, output json.RawMessage) (string, bool) {
	if name != NativePlanFinishTool {
		return "", false
	}
	var result struct {
		Status  string `json:"status"`
		Message string `json:"message"`
	}
	if json.Unmarshal(output, &result) != nil {
		return "", false
	}
	switch result.Status {
	case "completed", "blocked", "review_required":
		return result.Message, strings.TrimSpace(result.Message) != ""
	}
	return "", false
}

// 只识别既有受控工具返回的审批状态，不从模型自然语言推断批准。
func PlanApprovalText(output json.RawMessage) (string, bool) {
	var value struct {
		Status     string `json:"status"`
		Type       string `json:"type"`
		ProposalID string `json:"proposalId"`
	}
	if json.Unmarshal(output, &value) != nil {
		return "", false
	}
	if value.Status == "confirmation_required" || value.Type == "action_form" && value.Status == "pending" && value.ProposalID != "" {
		return "当前操作需要确认，请通过已有审批或操作表单处理；未完成计划已保留。", true
	}
	return "", false
}

// NativeQuestion 是本轮已持久记录的非敏感信息收集请求，不是权限审批。
type NativeQuestion struct {
	ID      string   `json:"id"`
	Message string   `json:"message"`
	Options []string `json:"options,omitempty"`
}
