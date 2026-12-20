package workspaceagent_test

import (
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"testing"
)

func TestMainHistoryKeepsWorkChangesButDoesNotReplayOrdinaryMemberSideChat(t *testing.T) {
	detail := workspaceagent.ConversationDetail{Turns: []workspaceagent.Turn{
		{ID: "side", MessageID: "side-msg", Status: workspaceagent.TurnSucceeded},
		{ID: "change", MessageID: "change-msg", Status: workspaceagent.TurnSucceeded, WorkRootID: "work"},
		{ID: "next", MessageID: "next-msg", Status: workspaceagent.TurnRunning},
	}, Messages: []workspaceagent.Message{
		{ID: "side-msg", TurnID: "side", Role: "user", Text: "private-side", Action: "role_agent_dispatch"},
		{ID: "side-reply", TurnID: "side", Role: "assistant", Text: "side-reply"},
		{ID: "change-msg", TurnID: "change", Role: "user", Text: "working-change", Action: "role_agent_dispatch"},
		{ID: "change-reply", TurnID: "change", Role: "assistant", Text: "change-result"},
		{ID: "next-msg", TurnID: "next", Role: "user", Text: "next"},
	}}
	history, err := workspaceagent.ContextMessages(detail, "next-msg", false)
	if err != nil || len(history) != 2 || history[0].Text != "working-change" {
		t.Fatalf("Main input=%+v %v", history, err)
	}
	if len(detail.Messages) != 5 {
		t.Fatal("model filtering changed durable Web history")
	}
	history, err = workspaceagent.ContextMessages(workspaceagent.MainConversationHistory(detail), "", true)
	if err != nil || len(history) != 2 {
		t.Fatalf("native history=%+v %v", history, err)
	}
}
