package application

import (
	"encoding/json"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	question "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

// conversationHasUnconfirmedQuestions 按持久提问的最新版本阻止未确认操作污染记忆，不以模型的完成回复代替用户决定。
func conversationHasUnconfirmedQuestions(detail workspaceagent.ConversationDetail, turnID string) bool {
	latest, valid := latestLearningQuestions(detail.Events, turnID)
	if !valid {
		return true
	}
	for _, value := range latest {
		if value.State != question.StateAnswered || value.WaitState != question.WaitReturned || value.DeliveryState != question.DeliveryAccepted {
			return true
		}
		var answers map[string]any
		if json.Unmarshal(value.Answers, &answers) != nil || answers["decision"] == "cancel" {
			return true
		}
	}
	return false
}

func latestLearningQuestions(events []workspaceagent.Event, turnID string) (map[string]question.Question, bool) {
	latest := map[string]question.Question{}
	for _, event := range events {
		if event.TurnID != turnID || event.Type != "question.updated" {
			continue
		}
		var value question.Question
		if json.Unmarshal(event.Data, &value) != nil || value.ID == "" || value.TurnID != turnID {
			return nil, false
		}
		if current, ok := latest[value.ID]; !ok || value.Revision > current.Revision {
			latest[value.ID] = value
		}
	}
	return latest, true
}
