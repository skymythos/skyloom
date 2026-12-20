package workspaceagent_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func appendHostedHistoryEvent(t *testing.T, f hostedHistoryFixture, sequence int, kind workspaceagent.EventType, payload any) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.repository.PoolForTest().Exec(t.Context(), `INSERT INTO workspace_agent_events(turn_id,sequence,type,payload,occurred_at) VALUES($1,$2,$3,$4,now())`, f.accepted.Turn.ID, sequence, kind, raw)
	if err != nil {
		t.Fatal(err)
	}
}

func TestPostgresHistoryObservationsMatchFullUsageWithoutPrivateBody(t *testing.T) {
	f := newHostedHistoryFixture(t, 120)
	_, err := f.repository.PoolForTest().Exec(t.Context(), `UPDATE workspace_agent_turns SET instructions=$2,mcp_selection=$3 WHERE id=$1`, f.accepted.Turn.ID,
		`{"sources":[{"kind":"selected_skill","id":"skill-a","name":"Review","version":"v1","enabled":true,"content":"private-frozen-content","files":[{"path":"SKILL.md","content":"cHJpdmF0ZQ=="}]}]}`,
		`{"artifacts":[{"kind":"mcp","id":"atlas","version":"v1"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	for index, record := range []native.RuntimeUsageEvent{
		{SchemaVersion: 1, EventID: "read", Kind: native.RuntimeUsageSkillRead, ID: "skill-a", Name: "Review", Version: "v1"},
		{SchemaVersion: 1, EventID: "read", Kind: native.RuntimeUsageSkillRead, ID: "skill-a", Name: "Review", Version: "v1"},
		{SchemaVersion: 1, EventID: "start", Kind: native.RuntimeUsageMCPStart, ID: "skymythos-platform", CallID: "platform"},
		{SchemaVersion: 1, EventID: "end", Kind: native.RuntimeUsageMCPEnd, ID: "skymythos-platform", CallID: "platform", Status: "canceled"},
	} {
		appendHostedHistoryEvent(t, f, 100+index, workspaceagent.EventRuntimeUsage, record)
	}
	appendHostedHistoryEvent(t, f, 200, workspaceagent.EventAgentACP, native.Event{Kind: "message", Text: strings.Repeat("private-stream-body", 1000)})
	appendHostedHistoryEvent(t, f, 201, workspaceagent.EventAgentACP, native.Event{Kind: "tool", ToolID: "native-call", Status: "in_progress", Text: "private-tool", MCP: &native.MCPToolIdentity{ID: "atlas", Name: "Atlas", ReleaseVersion: "v1"}})
	appendHostedHistoryEvent(t, f, 202, workspaceagent.EventAgentACP, native.Event{Kind: "failed", Status: "cancelled", ErrorCode: "cancelled"})
	appendHostedHistoryEvent(t, f, 203, workspaceagent.EventAgentACP, native.Event{Kind: "usage", ContextUsage: &native.ContextUsage{UsedTokens: 123, CapacityTokens: 1000}})
	full, err := f.service.GetConversation(t.Context(), f.user, f.workspace, f.accepted.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	page := f.page(t, api.HistoryQuery{Limit: 10})
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Instructions: &runtimeSkillResolver{available: true}, Skills: &runtimeReleaseResolver{available: true}})
	p := iam.Principal{SubjectID: f.user, WorkspaceIDs: []string{f.workspace}}
	expected, err := app.RuntimeUsageForTest(t.Context(), p, full)
	if err != nil {
		t.Fatal(err)
	}
	projected, err := app.ProjectHistoryObservationsForTest(t.Context(), p, page)
	if err != nil || !reflect.DeepEqual(expected, projected.RuntimeUsage) || projected.ContextUsage.UsedTokens != 123 {
		t.Fatalf("compact=%+v full=%+v err=%v", projected.RuntimeUsage, expected, err)
	}
	raw, _ := json.Marshal(page.HistoryObservations)
	for _, secret := range []string{"private-stream-body", "private-tool", "private-frozen-content", "SKILL.md"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("compact proof leaked %s", secret)
		}
	}
	if _, err = f.repository.PoolForTest().Exec(t.Context(), `UPDATE workspace_chat_conversations SET context_start_at=now()+interval '1 day' WHERE id=$1`, f.accepted.Conversation.ID); err != nil {
		t.Fatal(err)
	}
	if usage := f.page(t, api.HistoryQuery{}).HistoryObservations.ContextUsage; usage != nil {
		t.Fatalf("context reset restored obsolete usage: %+v", usage)
	}
}

func TestPostgresHistoryKeepsLatestQuestionAndLegacyUI(t *testing.T) {
	f := newHostedHistoryFixture(t, 120)
	_, err := f.repository.PoolForTest().Exec(t.Context(), `UPDATE workspace_agent_turns SET status='succeeded',completed_at=now() WHERE id=$1`, f.accepted.Turn.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.repository.PoolForTest().Exec(t.Context(), `UPDATE workspace_agent_turn_jobs SET state='succeeded',completed_at=now() WHERE turn_id=$1`, f.accepted.Turn.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.repository.PoolForTest().Exec(t.Context(), `INSERT INTO workspace_chat_messages(id,conversation_id,turn_id,role,text,created_at,delivered_at) VALUES('legacy-ui',$1,$2,'assistant','旧正文',now(),now())`, f.accepted.Conversation.ID, f.accepted.Turn.ID)
	if err != nil {
		t.Fatal(err)
	}
	appendHostedHistoryEvent(t, f, 100, workspaceagent.EventTurnSucceeded, map[string]any{"uiArtifacts": []workspaceagent.UIArtifact{{ToolCallID: "old-ui", Candidate: contentCandidate("历史结果")}}, "private": "private-terminal-body"})
	appendHostedHistoryEvent(t, f, 101, workspaceagent.EventQuestionRequested, map[string]any{"id": "question-old", "message": "请选择", "choices": []string{"a", "b"}})
	page := f.page(t, api.HistoryQuery{Limit: 10})
	if len(page.Events) != 1 || page.Events[0].Type != workspaceagent.EventQuestionRequested || !containsMessageID(page.Messages, f.accepted.Message.ID) {
		t.Fatalf("latest interaction absent: events=%+v", page.Events)
	}
	located := f.page(t, api.HistoryQuery{MessageID: "legacy-ui"})
	full, err := f.service.GetConversation(t.Context(), f.user, f.workspace, f.accepted.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	var expected, actual workspaceagent.Message
	for _, message := range full.Messages {
		if message.ID == "legacy-ui" {
			expected = message
		}
	}
	for _, message := range located.Messages {
		if message.ID == "legacy-ui" {
			actual = message
		}
	}
	if len(actual.Content) < 2 || !equalContent(expected.Content, actual.Content) {
		t.Fatalf("legacy UI changed: %+v", actual.Content)
	}
	raw, _ := json.Marshal(located)
	if strings.Contains(string(raw), "private-terminal-body") {
		t.Fatal("raw terminal body leaked into page")
	}
	_, err = f.service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{UserID: f.user, WorkspaceID: f.workspace, ConversationID: f.accepted.Conversation.ID, ConversationType: workspaceagent.ConversationTypeAssistantChat, Text: "新问题", IdempotencyKey: "new-turn", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	if events := f.page(t, api.HistoryQuery{Limit: 10}).Events; len(events) != 0 {
		t.Fatalf("old question remained authoritative: %+v", events)
	}
}

func TestPostgresHistorySupportsPreEpochCursorWithoutPrecisionLoss(t *testing.T) {
	for _, year := range []int{1960, 2500} {
		t.Run(time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC).Format("2006"), func(t *testing.T) {
			f := newHostedHistoryFixture(t, 0)
			// 日期按微秒递增，ID 刻意不按日期递增；前两页均有 nextBefore=0。
			for index, id := range []string{"y", "z", "a"} {
				at := time.Date(year, 1, 1, 0, 0, 0, (index+1)*1_000, time.UTC)
				_, err := f.repository.PoolForTest().Exec(t.Context(), `INSERT INTO workspace_chat_messages(id,conversation_id,role,text,created_at,delivered_at) VALUES($1,$2,'user','old',$3,$3)`, id, f.accepted.Conversation.ID, at)
				if err != nil {
					t.Fatal(err)
				}
			}
			query := api.HistoryQuery{Limit: 1}
			for index, id := range []string{"a", "z", "y"} {
				page := f.page(t, query)
				if len(page.History.PageMessageIDs) != 1 || page.History.PageMessageIDs[0] != id || page.History.HasOlderMessages != (index < 2) {
					t.Fatalf("date/ID window lost: %+v", page.History)
				}
				if index < 2 && (page.History.NextBefore == nil || page.History.NextBefore.Ordinal != 0 || page.History.NextBefore.ID != id) {
					t.Fatalf("opaque ID cursor changed: %+v", page.History)
				}
				query.Before = page.History.NextBefore
			}
		})
	}
}
