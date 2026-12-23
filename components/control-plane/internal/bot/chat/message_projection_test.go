package workspaceagent_test

import (
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"testing"
	"time"
)

func TestProjectConversationMessagesBreaksDeliveryTimestampTiesByFIFO(t *testing.T) {
	now := time.Now().UTC()
	messages := []workspaceagent.Message{
		{ID: "a-second-user", TurnID: "turn-second", Role: "user", Text: "second", CreatedAt: now, DeliveredAt: &now},
		{ID: "z-first-assistant", TurnID: "turn-first", Role: "assistant", Text: "answer first", CreatedAt: now, DeliveredAt: &now},
		{ID: "z-first-user", TurnID: "turn-first", Role: "user", Text: "first", CreatedAt: now, DeliveredAt: &now},
	}
	turns := []workspaceagent.Turn{{ID: "turn-first", MessageID: "z-first-user"}, {ID: "turn-second", MessageID: "a-second-user"}}
	got := workspaceagent.ProjectConversationMessagesForTest(messages, turns)
	if len(got) != 3 || got[0].Text != "first" || got[1].Text != "answer first" || got[2].Text != "second" {
		t.Fatalf("projection=%#v", got)
	}
}
