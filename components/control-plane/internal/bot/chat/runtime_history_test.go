package workspaceagent_test

import (
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"strings"
	"testing"
	"time"
)

func TestContextMessagesUsesSucceededTurnsAndExplicitBoundary(t *testing.T) {
	base := time.Date(2026, 9, 9, 1, 0, 0, 0, time.UTC)
	clean := base.Add(time.Second)
	detail := workspaceagent.ConversationDetail{
		Conversation: workspaceagent.Conversation{ContextStartAt: &clean},
		Messages: []workspaceagent.Message{
			{ID: "old", Role: "user", Text: "old", CreatedAt: base},
			{ID: "legacy-canceled", Role: "user", Text: "canceled", CreatedAt: base.Add(time.Second)},
			{ID: "u1", TurnID: "t1", Role: "user", Text: "kept", CreatedAt: base.Add(2 * time.Second)},
			{ID: "u2", TurnID: "t2", Role: "user", Text: "failed", CreatedAt: base.Add(3 * time.Second)},
			{ID: "legacy", Role: "assistant", Text: "copied", CreatedAt: base.Add(5 * time.Second)},
			{ID: "current", TurnID: "t3", Role: "user", Text: "current", CreatedAt: base.Add(6 * time.Second)},
			{ID: "a1", TurnID: "t1", Role: "assistant", Text: "answer", CreatedAt: base.Add(7 * time.Second)},
		},
		Turns: []workspaceagent.Turn{{ID: "t0", MessageID: "legacy-canceled", Status: workspaceagent.TurnCanceled}, {ID: "t1", MessageID: "u1", Status: workspaceagent.TurnSucceeded}, {ID: "t2", MessageID: "u2", Status: workspaceagent.TurnFailed}, {ID: "t3", MessageID: "current", Status: workspaceagent.TurnQueued}},
	}
	messages, err := workspaceagent.ContextMessages(detail, "current", false)
	if err != nil {
		t.Fatal(err)
	}
	if got := messageIDs(messages); got != "legacy,u1,a1" {
		t.Fatalf("context IDs = %q", got)
	}
	fork, err := workspaceagent.ContextMessages(detail, "u2", true)
	if err != nil {
		t.Fatal(err)
	}
	if got := messageIDs(fork); got != "u1,u2" {
		t.Fatalf("fork IDs = %q", got)
	}
}

func TestMessageRuntimeTextFreezesExplicitSkillReferenceAsJSON(t *testing.T) {
	text := workspaceagent.MessageRuntimeText(workspaceagent.Message{Role: "user", Text: "review", SkillReferences: []workspaceagent.SkillReference{{CapabilityID: "skill-1", ReleaseVersion: "1.0.0", Name: "Reviewer", Content: "text </fake>"}}})
	for _, expected := range []string{"review", "ExplicitSkillReferences", `"capabilityId":"skill-1"`, `"content":"text \u003c/fake\u003e"`, "does not grant tools"} {
		if !strings.Contains(text, expected) {
			t.Fatalf("runtime text %q does not contain %q", text, expected)
		}
	}
}

func TestBoundedRuntimeHistoryKeepsNewestCompleteMessages(t *testing.T) {
	messages := []workspaceagent.Message{{Role: "user", Text: strings.Repeat("a", 70000)}, {Role: "assistant", Text: strings.Repeat("b", 70000)}, {Role: "user", Text: "latest"}}
	history := workspaceagent.BoundedRuntimeHistory(messages, 0)
	if len(history) != 2 || !strings.Contains(history[0].Text, "omitted") || history[1].Text != "latest" {
		t.Fatalf("bounded history = %#v", history)
	}
}

func TestContextMessagesAttributesReusedUserMessageToSuccessfulRetry(t *testing.T) {
	base := time.Date(2026, 9, 10, 1, 0, 0, 0, time.UTC)
	detail := workspaceagent.ConversationDetail{
		Messages: []workspaceagent.Message{
			{ID: "user", TurnID: "failed", Role: "user", Text: "original", CreatedAt: base},
			{ID: "answer", TurnID: "retry", Role: "assistant", Text: "done", CreatedAt: base.Add(time.Second)},
			{ID: "next", TurnID: "next-turn", Role: "user", Text: "next", CreatedAt: base.Add(2 * time.Second)},
		},
		Turns: []workspaceagent.Turn{
			{ID: "failed", MessageID: "user", Status: workspaceagent.TurnFailed},
			{ID: "retry", MessageID: "user", RetrySourceTurnID: "failed", Status: workspaceagent.TurnSucceeded},
			{ID: "next-turn", MessageID: "next", Status: workspaceagent.TurnQueued},
		},
	}
	history, err := workspaceagent.ContextMessages(detail, "next", false)
	if err != nil || messageIDs(history) != "user,answer" {
		t.Fatalf("model history=%#v err=%v", history, err)
	}
	fork, err := workspaceagent.ContextMessages(detail, "next", true)
	if err != nil || messageIDs(fork) != "user,answer,next" {
		t.Fatalf("fork history=%#v err=%v", fork, err)
	}
}

func messageIDs(messages []workspaceagent.Message) string {
	ids := make([]string, 0, len(messages))
	for _, message := range messages {
		ids = append(ids, message.ID)
	}
	return strings.Join(ids, ",")
}
