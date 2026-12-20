package workspaceagent_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

func diagnosticHistoryEvent(t *testing.T, turnID, id string, at time.Time) workspaceagent.Event {
	t.Helper()
	payload, err := json.Marshal(workspaceagent.SandboxDiagnosticReceipt{Report: sandboxdiagnostic.Report{
		DelegationID: id, ContextID: id, Status: "completed", Text: "saved answer", Target: sandboxdiagnostic.Target{Kind: "project", ID: "project-a"}}, Question: "saved question"})
	if err != nil {
		t.Fatal(err)
	}
	return workspaceagent.Event{Type: workspaceagent.EventType(workspaceagent.SandboxDiagnosticEvent), TurnID: turnID, OccurredAt: at, Data: payload}
}

// TestSandboxDiagnosticHistoryRespectsContextReset 保留历史回执用于查看，但重置前的报告不能再次注入模型上下文。
func TestSandboxDiagnosticHistoryRespectsContextReset(t *testing.T) {
	resetAt := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	detail := workspaceagent.ConversationDetail{Turns: []workspaceagent.Turn{{ID: "previous"}, {ID: "current"}}, Events: []workspaceagent.Event{
		diagnosticHistoryEvent(t, "previous", "old", resetAt.Add(-time.Second)),
		diagnosticHistoryEvent(t, "current", "new", resetAt.Add(time.Second)),
	}}
	detail.Conversation.ContextStartAt = &resetAt
	if _, _, err := workspaceagent.SandboxDiagnosticHistory(detail, "current", "old"); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("reset history accepted: %v", err)
	}
	if receipt, history, err := workspaceagent.SandboxDiagnosticHistory(detail, "current", "new"); err != nil || receipt.DelegationID != "new" || len(history) != 2 {
		t.Fatalf("new context history=%+v err=%v", history, err)
	}
	if _, found := workspaceagent.FindSandboxDiagnostic(detail, "old"); !found || len(detail.Events) != 2 {
		t.Fatal("context reset removed saved receipt")
	}
}

// TestSandboxDiagnosticHistoryExcludesFutureTurns 使用轮次顺序隔离未来回执，即使事件时钟早于当前轮次也不能读取。
func TestSandboxDiagnosticHistoryExcludesFutureTurns(t *testing.T) {
	now := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	detail := workspaceagent.ConversationDetail{Turns: []workspaceagent.Turn{{ID: "previous"}, {ID: "current"}, {ID: "future"}}, Events: []workspaceagent.Event{
		diagnosticHistoryEvent(t, "previous", "past", now),
		diagnosticHistoryEvent(t, "future", "future", now.Add(-time.Second)),
	}}
	if _, _, err := workspaceagent.SandboxDiagnosticHistory(detail, "current", "future"); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("future turn accepted: %v", err)
	}
	if _, history, err := workspaceagent.SandboxDiagnosticHistory(detail, "current", "past"); err != nil || len(history) != 2 {
		t.Fatalf("past history=%+v err=%v", history, err)
	}
	if _, _, err := workspaceagent.SandboxDiagnosticHistory(detail, "missing", "past"); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("unknown current turn accepted history: %v", err)
	}
}
