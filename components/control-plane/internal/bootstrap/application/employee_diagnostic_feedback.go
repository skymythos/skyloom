package application

import (
	"encoding/hex"
	"strings"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

// diagnosticUserValidation 仅识别原始用户输入中的显式确认；调用方每次重新鉴权读取会话。
// 最新否认或尚未终态的确认使旧确认失效；回执只引用原始消息，不声称运行过自动测试。
func diagnosticUserValidation(detail workspaceagent.ConversationDetail, executionID string) (receiptID string, supported bool) {
	if !diagnosticExecutionIDValid(executionID) {
		return "", false
	}
	turns := map[string]workspaceagent.Turn{}
	for _, turn := range detail.Turns {
		turns[turn.ID] = turn
	}
	var latest *workspaceagent.Message
	var latestTurn workspaceagent.Turn
	for _, message := range detail.Messages {
		turn := turns[message.TurnID]
		if !diagnosticOriginalUserMessage(detail.Conversation, message, turn) {
			continue
		}
		if _, matches := diagnosticFeedbackLine(message.Text, executionID); !matches {
			continue
		}
		if latest != nil && diagnosticMessageBefore(message, *latest) {
			continue
		}
		copy := message
		latest, latestTurn = &copy, turn
	}
	if latest == nil {
		return "", false
	}
	positive, _ := diagnosticFeedbackLine(latest.Text, executionID)
	return latest.ID, positive && diagnosticFeedbackTerminal(latestTurn.Status)
}

func diagnosticFeedbackLine(text, executionID string) (positive bool, matches bool) {
	line, _, _ := strings.Cut(text, "\n")
	switch line {
	case "诊断验证通过 " + executionID:
		return true, true
	case "诊断验证不通过 " + executionID:
		return false, true
	default:
		return false, false
	}
}

func diagnosticOriginalUserMessage(conversation workspaceagent.Conversation, message workspaceagent.Message, turn workspaceagent.Turn) bool {
	if !diagnosticFeedbackScope(conversation, message, turn) {
		return false
	}
	if message.Role != "user" || message.Sender != nil || message.ID == "" || message.TurnID == "" || message.CreatedAt.IsZero() {
		return false
	}
	return turn.ID == message.TurnID && turn.MessageID == message.ID && turn.Text == message.Text
}

func diagnosticFeedbackScope(conversation workspaceagent.Conversation, message workspaceagent.Message, turn workspaceagent.Turn) bool {
	if conversation.ID == "" || conversation.WorkspaceID == "" || conversation.UserID == "" {
		return false
	}
	return message.ConversationID == conversation.ID && turn.ConversationID == conversation.ID &&
		turn.WorkspaceID == conversation.WorkspaceID && turn.UserID == conversation.UserID
}

func diagnosticExecutionIDValid(executionID string) bool {
	decoded, err := hex.DecodeString(executionID)
	return err == nil && len(decoded) == 16 && strings.ToLower(executionID) == executionID
}

func diagnosticMessageBefore(message, other workspaceagent.Message) bool {
	if !message.CreatedAt.Equal(other.CreatedAt) {
		return message.CreatedAt.Before(other.CreatedAt)
	}
	return message.NativeSequence < other.NativeSequence
}

func diagnosticFeedbackTerminal(status workspaceagent.TurnStatus) bool {
	switch status {
	case workspaceagent.TurnSucceeded, workspaceagent.TurnFailed, workspaceagent.TurnCanceled:
		return true
	default:
		return false
	}
}
