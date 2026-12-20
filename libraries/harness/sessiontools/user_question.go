package sessiontools

import (
	"encoding/json"

	userquestionv1 "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

const (
	// AskUserToolName 是结构化提问工具的稳定协议名称。
	AskUserToolName = "skymythos_ask_user__v1"
	// AskUserDescription 描述结构化提问工具的等待语义。
	AskUserDescription = "提出一个必要的结构化非敏感问题，并暂停当前工具调用直到用户回答、拒绝、取消或执行中断；问题本身不会自动过期。schema 仅支持顶层平铺 object。"
	// AskUserInputSchema 是结构化提问工具的 JSON Schema。
	AskUserInputSchema = `{"type":"object","additionalProperties":false,"required":["message","schema"],"properties":{"message":{"type":"string","minLength":1,"maxLength":8000},"schema":{"type":"object"},"timeoutSeconds":{"type":"integer","minimum":1,"maximum":3600,"description":"兼容旧调用；不影响问题有效期"}}}`
	// AskUserOutputSchema 是结构化提问工具的输出 JSON Schema。
	AskUserOutputSchema = `{"type":"object","additionalProperties":false,"required":["questionId","action"],"properties":{"questionId":{"type":"string"},"action":{"type":"string","enum":["accept","decline","cancel","timed_out"]},"answers":{"type":"object"},"reason":{"type":"string"}}}`
)

// QuestionResult 将持久化问题转换为工具协议结果，保留状态、答案与结束原因。
func QuestionResult(question userquestionv1.Question) (json.RawMessage, error) {
	result := map[string]any{"questionId": question.ID, "action": questionStateAction(question.State)}
	if question.State == userquestionv1.StateTimedOut {
		result["action"] = "timed_out"
	}
	if len(question.Answers) > 0 {
		var answers any
		if json.Unmarshal(question.Answers, &answers) == nil {
			result["answers"] = answers
		}
	}
	if question.WaitReason != "" {
		result["reason"] = question.WaitReason
	}
	return json.Marshal(result)
}

func questionStateAction(state string) string {
	switch state {
	case userquestionv1.StateAnswered:
		return userquestionv1.ActionAccept
	case userquestionv1.StateDeclined:
		return userquestionv1.ActionDecline
	case userquestionv1.StateTimedOut:
		return "timed_out"
	default:
		return userquestionv1.ActionCancel
	}
}
