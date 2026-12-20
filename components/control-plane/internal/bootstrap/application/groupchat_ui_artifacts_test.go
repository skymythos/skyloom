package application

import (
	"encoding/json"
	"testing"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

func TestGroupTurnContentUsesOnlyMatchingFormalMessage(t *testing.T) {
	t.Parallel()
	var composer chatcontent.Composer
	composer.AppendText("说明")
	composer.Present("selected", json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Summary","key":"result","props":{}}}}`))
	composer.AppendText("结论")
	detail := chat.ConversationDetail{
		Messages: []chat.Message{{TurnID: "other", Role: "assistant", Text: "私人结果"}, {TurnID: "turn", Role: "assistant", Action: "role_agent_result", Text: "成员私有输出"}, {TurnID: "turn", Role: "assistant", Text: "说明结论", Content: composer.Parts()}},
		Events:   []chat.Event{{TurnID: "turn", Type: chat.EventAgentACP, Data: json.RawMessage(`{"kind":"tool","status":"completed","toolId":"private","data":{"uiArtifact":{}}}`)}},
	}
	parts := groupTurnContent(detail, "turn", chat.TurnSucceeded)
	if len(parts) != 3 || parts[0].Text != "说明" || parts[1].ToolCallID != "selected" || parts[2].Text != "结论" {
		t.Fatalf("unexpected formal message: %#v", parts)
	}
	parts[1].Candidate[0] = '!'
	if !json.Valid(detail.Messages[2].Content[1].Candidate) {
		t.Fatal("shared output aliases the source message")
	}
}

func TestGroupTurnFailureNeverSharesSuccessfulUI(t *testing.T) {
	t.Parallel()
	var composer chatcontent.Composer
	composer.Present("secret", json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Summary","key":"result","props":{}}}}`))
	detail := chat.ConversationDetail{Messages: []chat.Message{{TurnID: "turn", Role: "assistant", Content: composer.Parts()}}}
	for _, status := range []chat.TurnStatus{chat.TurnFailed, chat.TurnCanceled, chat.TurnRunning} {
		for _, part := range groupTurnContent(detail, "turn", status) {
			if part.Type == "ui" {
				t.Fatalf("status %s leaked successful UI", status)
			}
		}
	}
	if got := groupTurnContent(detail, "turn", chat.TurnSucceeded); len(got) != 1 || got[0].ToolCallID != "secret" {
		t.Fatalf("UI-only result lost: %#v", got)
	}
}
