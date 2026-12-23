package workspaceagent

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

type QuestionResponseAction string

const (
	QuestionResponseAccept  QuestionResponseAction = "accept"
	QuestionResponseDecline QuestionResponseAction = "decline"
	QuestionResponseCancel  QuestionResponseAction = "cancel"
)

// QuestionResponse identifies the exact completed Turn and server-issued
// question to continue. It is persisted in the next Turn's accepted event.
type QuestionResponse struct {
	TurnID     string                 `json:"turnId"`
	QuestionID string                 `json:"questionId"`
	Action     QuestionResponseAction `json:"action"`
	Answer     string                 `json:"answer,omitempty"`
}

func normalizeQuestionResponse(value *QuestionResponse) *QuestionResponse {
	if value == nil {
		return nil
	}
	result := *value
	result.TurnID = strings.TrimSpace(result.TurnID)
	result.QuestionID = strings.TrimSpace(result.QuestionID)
	result.Answer = strings.TrimSpace(result.Answer)
	return &result
}

func cloneQuestionResponse(value *QuestionResponse) *QuestionResponse {
	if value == nil {
		return nil
	}
	result := *value
	return &result
}

func validQuestionResponse(value *QuestionResponse) bool {
	if value == nil {
		return true
	}
	if value.TurnID == "" || len(value.TurnID) > 200 || value.QuestionID == "" || len(value.QuestionID) > 200 || len(value.Answer) > 32<<10 {
		return false
	}
	switch value.Action {
	case QuestionResponseAccept:
		return value.Answer != ""
	case QuestionResponseDecline, QuestionResponseCancel:
		return value.Answer == ""
	default:
		return false
	}
}

func sameQuestionResponse(left, right *QuestionResponse) bool {
	left, right = normalizeQuestionResponse(left), normalizeQuestionResponse(right)
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

// validateQuestionContinuation is shared by the in-memory and PostgreSQL
// repositories. turns must be in conversation order and events in cursor order.
func validateQuestionContinuation(turns []Turn, events []Event, response *QuestionResponse) (agentruntime.NativeQuestion, error) {
	if response == nil {
		return agentruntime.NativeQuestion{}, nil
	}
	if !validQuestionResponse(response) || len(turns) == 0 {
		return agentruntime.NativeQuestion{}, ErrConflict
	}
	latest := turns[len(turns)-1]
	if latest.ID != response.TurnID || latest.Status != TurnSucceeded {
		return agentruntime.NativeQuestion{}, ErrConflict
	}
	var question agentruntime.NativeQuestion
	for _, event := range events {
		if event.TurnID != response.TurnID || event.Type != EventQuestionRequested {
			continue
		}
		var candidate agentruntime.NativeQuestion
		if json.Unmarshal(event.Data, &candidate) != nil || strings.TrimSpace(candidate.ID) == "" || strings.TrimSpace(candidate.Message) == "" {
			return agentruntime.NativeQuestion{}, ErrConflict
		}
		question = candidate
	}
	if question.ID != response.QuestionID {
		return agentruntime.NativeQuestion{}, ErrConflict
	}
	return question, nil
}

func questionResponseText(question agentruntime.NativeQuestion, response *QuestionResponse) string {
	switch response.Action {
	case QuestionResponseAccept:
		return fmt.Sprintf("针对问题“%s”，用户回答：%s", question.Message, response.Answer)
	case QuestionResponseDecline:
		return fmt.Sprintf("针对问题“%s”，用户拒绝回答。", question.Message)
	default:
		return fmt.Sprintf("针对问题“%s”，用户取消了本次提问。", question.Message)
	}
}

func questionResponseFromAcceptance(accepted Acceptance) *QuestionResponse {
	for _, event := range accepted.Events {
		if event.Type != EventTurnAccepted {
			continue
		}
		var data struct {
			QuestionResponse *QuestionResponse `json:"questionResponse"`
		}
		if json.Unmarshal(event.Data, &data) == nil {
			return normalizeQuestionResponse(data.QuestionResponse)
		}
	}
	return nil
}

func initialEventMatchesQuestionResponse(event Event, expected *QuestionResponse) bool {
	var data struct {
		QuestionResponse *QuestionResponse `json:"questionResponse"`
	}
	return json.Unmarshal(event.Data, &data) == nil && sameQuestionResponse(data.QuestionResponse, expected)
}
