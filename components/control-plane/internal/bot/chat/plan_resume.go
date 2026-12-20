package workspaceagent

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

// resumedNativePlan 只恢复本轮正式回答的问题所绑定的可见计划，不从用户文字推断接续关系。
func resumedNativePlan(detail ConversationDetail, turn Turn) []planEntry {
	if strings.TrimSpace(turn.ID) == "" || turn.ConversationID == "" || turn.ConversationID != detail.Conversation.ID {
		return nil
	}
	response := acceptedQuestionResponse(detail.Events, turn.ID)
	if response == nil || response.Action != QuestionResponseAccept || !validQuestionResponse(response) {
		return nil
	}

	answerIndex, sourceIndex := -1, -1
	for index, candidate := range detail.Turns {
		if candidate.ID == turn.ID {
			answerIndex = index
		}
		if candidate.ID == response.TurnID {
			sourceIndex = index
		}
	}
	if answerIndex < 1 || sourceIndex != answerIndex-1 || detail.Turns[sourceIndex].ConversationID != turn.ConversationID || detail.Turns[sourceIndex].Status != TurnSucceeded {
		return nil
	}
	if !visibleQuestion(detail, response) {
		return nil
	}

	var latest []planEntry
	for _, event := range detail.Events {
		if event.TurnID != response.TurnID || event.Type != EventPlanUpdated || !visiblePlanEvent(detail.Conversation, event) {
			continue
		}
		var payload struct {
			Entries []planEntry `json:"entries"`
		}
		if json.Unmarshal(event.Data, &payload) != nil || !validResumedPlan(payload.Entries) {
			return nil
		}
		latest = append(latest[:0], payload.Entries...)
	}
	if len(latest) == 0 {
		return nil
	}
	return append([]planEntry(nil), latest...)
}

func acceptedQuestionResponse(events []Event, turnID string) *QuestionResponse {
	for _, event := range events {
		if event.TurnID != turnID || event.Type != EventTurnAccepted {
			continue
		}
		var payload struct {
			QuestionResponse *QuestionResponse `json:"questionResponse"`
		}
		if json.Unmarshal(event.Data, &payload) != nil || !validQuestionResponse(payload.QuestionResponse) {
			return nil
		}
		return normalizeQuestionResponse(payload.QuestionResponse)
	}
	return nil
}

func visibleQuestion(detail ConversationDetail, response *QuestionResponse) bool {
	for _, event := range detail.Events {
		if event.TurnID != response.TurnID || event.Type != EventQuestionRequested || !visiblePlanEvent(detail.Conversation, event) {
			continue
		}
		var question agentruntime.NativeQuestion
		if json.Unmarshal(event.Data, &question) == nil && question.ID == response.QuestionID && strings.TrimSpace(question.Message) != "" {
			return true
		}
	}
	return false
}

func visiblePlanEvent(conversation Conversation, event Event) bool {
	return conversation.ContextStartAt == nil || !event.OccurredAt.Before(*conversation.ContextStartAt)
}

func validResumedPlan(entries []planEntry) bool {
	if len(entries) == 0 || len(entries) > 40 {
		return false
	}
	seen := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if strings.TrimSpace(entry.Content) == "" || utf8.RuneCountInString(entry.Content) > 1000 || (entry.ID != "" && (strings.TrimSpace(entry.ID) != entry.ID || len(entry.ID) > 80)) {
			return false
		}
		switch entry.Status {
		case "pending", "in_progress", "completed":
		default:
			return false
		}
		switch entry.Priority {
		case "high", "medium", "low":
		default:
			return false
		}
		if entry.ID != "" {
			if _, exists := seen[entry.ID]; exists {
				return false
			}
			seen[entry.ID] = struct{}{}
		}
	}
	return true
}
