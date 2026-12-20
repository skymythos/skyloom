package agentconversation

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 长时提醒须同时供人检查与主 Agent 协调，不能改变子执行状态或伪造失败。
func TestThreadSupervisionReminderIsVisibleAndKeepsCoordination(t *testing.T) {
	t.Parallel()
	s, thread, turn, now := supervisionFixture(t)
	parent, err := s.conversation(t.Context(), s.db, thread.WorkspaceID, thread.ParentConversationID)
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.Detail(t.Context(), thread.WorkspaceID, thread.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Time{now, now.Add(time.Hour)} {
		if err = s.SuperviseProjectThreads(t.Context(), at); err != nil {
			t.Fatal(err)
		}
	}
	assertSupervisionReminder(t, s, parent, thread)
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(s.root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	reopened.SetProjectMemoryBackend(s.projectMemoryBackend())
	if err = reopened.SuperviseProjectThreads(t.Context(), now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	assertSupervisionReminder(t, reopened, parent, thread)
	batches, err := reopened.PendingCollaboration(t.Context())
	if err != nil || len(batches) != 1 || len(batches[0].Receipts) != 1 {
		t.Fatalf("coordination batches=%+v err=%v", batches, err)
	}
	continued := inboxAcceptance(batches[0])
	continued.Conversation = parent
	accepted, _, err := reopened.Accept(t.Context(), continued, "supervision-continue")
	if err != nil || accepted.Message.Action != projectThreadCoordinationAction {
		t.Fatalf("coordination admission=%+v err=%v", accepted, err)
	}
	after, err := reopened.Detail(t.Context(), thread.WorkspaceID, thread.ID)
	if err != nil || digest(before.Turns) != digest(after.Turns) || after.Turns[0].ID != turn.ID || after.Turns[0].Status != "running" {
		t.Fatalf("reminder mutated child=%+v err=%v", after.Turns, err)
	}
	if err = reopened.Close(); err != nil {
		t.Fatal(err)
	}
}

func assertSupervisionReminder(t *testing.T, s *Store, parent api.Conversation, thread api.Thread) {
	t.Helper()
	detail, err := s.Detail(t.Context(), parent.WorkspaceID, parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	var reminders []api.Message
	for _, message := range detail.Messages {
		if message.Action == "project_thread_attention" {
			reminders = append(reminders, message)
		}
	}
	if len(reminders) != 1 {
		t.Fatalf("visible reminders=%+v", reminders)
	}
	message := reminders[0]
	if message.Role != "system" || message.TurnID != "" || len(message.Text) > 200 || !strings.Contains(message.Text, "仍在运行") || !strings.Contains(message.Text, "检查") {
		t.Fatalf("misleading reminder=%+v", message)
	}
	if len(message.ThreadReferences) != 1 || message.ThreadReferences[0].ConversationID != thread.ID || message.ThreadReferences[0].ProjectID != thread.ProjectID {
		t.Fatalf("imprecise reminder reference=%+v", message.ThreadReferences)
	}
	var raw []byte
	if err = s.db.QueryRow(`SELECT document FROM events WHERE conversation=? AND json_extract(document,'$.type')='project.thread.attention'`, parent.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var event api.Event
	var data struct {
		Message     api.Message `json:"message"`
		ThreadID    string      `json:"threadId"`
		FailureCode string      `json:"failureCode"`
	}
	if json.Unmarshal(raw, &event) != nil || json.Unmarshal(event.Data, &data) != nil || event.TurnID != "" || data.ThreadID != thread.ID || data.Message.ID != message.ID || data.FailureCode != "" {
		t.Fatalf("reminder event=%s", raw)
	}
	var count int
	if err = s.db.QueryRow(`SELECT count(*) FROM events WHERE conversation=? AND json_extract(document,'$.type') IN ('project.thread.attention','project.thread.failed')`, parent.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("duplicate or failed events=%d err=%v", count, err)
	}
}

// 提醒、监督回执与通知须同事务提交；通知失败后重试不能丢失或重复提醒。
func TestThreadSupervisionReminderIsAtomic(t *testing.T) {
	t.Parallel()
	s, thread, _, now := supervisionFixture(t)
	if _, err := s.db.Exec(`CREATE TRIGGER reject_reminder BEFORE INSERT ON events WHEN json_extract(NEW.document,'$.type')='project.thread.attention' BEGIN SELECT RAISE(ABORT,'notification unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.SuperviseProjectThreads(t.Context(), now); err == nil {
		t.Fatal("failed reminder was acknowledged")
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM messages WHERE json_extract(document,'$.action')='project_thread_attention'`).Scan(&count); err != nil || count != 0 || attentionCount(t, s) != 0 {
		t.Fatalf("partial reminder count=%d receipts=%d err=%v", count, attentionCount(t, s), err)
	}
	if _, err := s.db.Exec(`DROP TRIGGER reject_reminder`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.SuperviseProjectThreads(t.Context(), now); err != nil {
			t.Fatal(err)
		}
	}
	parent, err := s.conversation(t.Context(), s.db, thread.WorkspaceID, thread.ParentConversationID)
	if err != nil {
		t.Fatal(err)
	}
	assertSupervisionReminder(t, s, parent, thread)
}

// 新代次、已完成与等待输入的旧执行不能产生新的人工提醒。
func TestThreadSupervisionReminderSkipsObsoleteWork(t *testing.T) {
	t.Parallel()
	for _, mutation := range []string{"completed", "generation", "source_canceled", "permission", "question", "archived"} {
		t.Run(mutation, func(t *testing.T) {
			s, thread, turn, now := supervisionFixture(t)
			mutateSupervisionFixture(t, s, thread, turn, mutation)
			if err := s.SuperviseProjectThreads(t.Context(), now); err != nil {
				t.Fatal(err)
			}
			var count int
			if err := s.db.QueryRow(`SELECT count(*) FROM messages WHERE json_extract(document,'$.action')='project_thread_attention'`).Scan(&count); err != nil || count != 0 {
				t.Fatalf("obsolete work reminder=%d err=%v", count, err)
			}
		})
	}
}
