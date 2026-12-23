package agentconversation

import (
	"encoding/json"
	"errors"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 用真实 SQLite Store 验证平台回执能够落盘，并仍受运行中 Turn 的边界限制。
func TestAppendPlatformAssistantReceiptPersistsAndFencesTurn(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	accepted := fixture("assistant-delegation")
	if _, _, err := store.Accept(t.Context(), accepted, "source"); err != nil {
		t.Fatal(err)
	}
	receipt := native.PlatformAssistantReceipt{DelegationID: "diagnosis-a", Status: "running", Question: "分析 task-a", Target: &native.PlatformAssistantTarget{Kind: "task", ID: "task-a"}}
	data, _ := json.Marshal(receipt)
	event := api.Event{Type: native.PlatformAssistantDelegationEventType, Data: data}
	if err := store.AppendPlatformEvent(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, event); !errors.Is(err, ErrConflict) {
		t.Fatalf("queued Turn accepted receipt: %v", err)
	}
	if err := store.Start(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendPlatformEvent(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, event); err != nil {
		t.Fatal(err)
	}
	receipt.Status, receipt.Report = "completed", "会话启动失败，底层原因待查"
	event.Data, _ = json.Marshal(receipt)
	if err := store.AppendPlatformEvent(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, event); err != nil {
		t.Fatal(err)
	}
	detail, err := store.Detail(t.Context(), "workspace", accepted.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	var statuses []string
	for _, event := range detail.Events {
		if event.Type == native.PlatformAssistantDelegationEventType {
			var persisted native.PlatformAssistantReceipt
			_ = json.Unmarshal(event.Data, &persisted)
			statuses = append(statuses, persisted.Status)
		}
	}
	if len(statuses) != 2 || statuses[0] != "running" || statuses[1] != "completed" {
		t.Fatalf("persisted receipt statuses=%v", statuses)
	}
	for _, event := range []api.Event{
		{Type: native.PlatformAssistantDelegationEventType, Data: json.RawMessage(`{}`)},
		{Type: native.PlatformAssistantDelegationEventType, Data: json.RawMessage(`{"delegationId":"a","question":"q","status":"completed","report":""}`)},
		{Type: "untrusted.event", Data: json.RawMessage(`{}`)},
		{Type: native.PlatformAssistantDelegationEventType, Data: json.RawMessage(`bad json`)},
	} {
		if err := store.AppendPlatformEvent(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, event); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid receipt accepted: %v", err)
		}
	}
	if err := store.AppendPlatformEvent(t.Context(), "other-workspace", accepted.Conversation.ID, accepted.Turn.ID, event); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign Workspace accepted: %v", err)
	}
}

func TestAppendSkybotScheduleUpdatedEventPersistsAndValidates(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	accepted := fixture("schedule-event")
	if _, _, err := store.Accept(t.Context(), accepted, "source"); err != nil {
		t.Fatal(err)
	}
	if err := store.Start(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	valid := api.Event{
		Type: "skybot.schedule.updated",
		Data: json.RawMessage(`{"action":"create","schedule":{"id":"skybot-sched-1","name":"每日巡检","workspaceId":"workspace"}}`),
	}
	if err := store.AppendPlatformEvent(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, valid); err != nil {
		t.Fatalf("valid skybot.schedule.updated rejected: %v", err)
	}
	report := api.Event{
		Type: "skybot.schedule.updated",
		Data: json.RawMessage(`{"action":"report","schedule":{"id":"skybot-sched-1","name":"巡检"},"run":{"id":"run-1","outcome":"finding"}}`),
	}
	if err := store.AppendPlatformEvent(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, report); err != nil {
		t.Fatalf("valid report skybot.schedule.updated rejected: %v", err)
	}
	for _, invalid := range []api.Event{
		{Type: "skybot.schedule.updated", Data: json.RawMessage(`{"action":"unknown","schedule":{"id":"s1"}}`)},
		{Type: "skybot.schedule.updated", Data: json.RawMessage(`{"action":"create"}`)},
		{Type: "skybot.schedule.updated", Data: json.RawMessage(`bad`)},
	} {
		if err := store.AppendPlatformEvent(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, invalid); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid skybot.schedule.updated accepted: %s err=%v", string(invalid.Data), err)
		}
	}
	detail, err := store.Detail(t.Context(), "workspace", accepted.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range detail.Events {
		if ev.Type == "skybot.schedule.updated" {
			found = true
		}
	}
	if !found {
		t.Fatalf("persisted detail.Events missing skybot.schedule.updated: %#v", detail.Events)
	}
}
