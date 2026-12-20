package workspaceagent_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func addProjectWorkMessage(f *threadToolFixture, conversation, id, turn, text string, ordinal int) {
	f.repo.Mu.Lock()
	defer f.repo.Mu.Unlock()
	at := time.Unix(int64(ordinal), 0)
	f.repo.Messages[id] = workspaceagent.Message{ID: id, ConversationID: conversation, TurnID: turn, Role: "user", Text: text, CreatedAt: at, DeliveredAt: &at}
}

// 翻阅历史以消息身份为锚点，新增尾部消息不改变旧分页；长正文按字符续读不破坏中文。
func TestProjectWorkRecallHistoryAndLongMessageContinuation(t *testing.T) {
	f := newThreadToolFixture(t)
	for index := range 5 {
		addProjectWorkMessage(f, f.repo.thread.ID, fmt.Sprintf("m%d", index), "child-turn", strings.Repeat("中", 1300), index)
	}
	var first workspaceagent.ProjectWorkContext
	recallProjectWork(t, f, workspaceagent.ProjectWorkRecallArguments{ThreadID: f.repo.thread.ID, Limit: 2}, &first)
	if len(first.Messages) != 2 || first.Messages[0].ID != "m3" || first.NextHistory == nil || first.NextHistory.BeforeMessageID != "m3" {
		t.Fatalf("page=%+v", first)
	}
	chunk := first.Messages[0]
	if len([]rune(chunk.Text)) != 1200 || !chunk.TextTruncated || chunk.Next == nil || chunk.Next.TextOffset != 1200 {
		t.Fatalf("chunk=%+v", chunk)
	}
	addProjectWorkMessage(f, f.repo.thread.ID, "m5", "child-turn", "new tail", 5)
	var older workspaceagent.ProjectWorkContext
	recallProjectWork(t, f, *first.NextHistory, &older)
	if len(older.Messages) != 2 || older.Messages[0].ID != "m1" || older.Messages[1].ID != "m2" || older.NextHistory == nil {
		t.Fatalf("history shifted=%+v", older)
	}
	var remainder workspaceagent.ProjectWorkMessageChunk
	recallProjectWork(t, f, *chunk.Next, &remainder)
	if remainder.Text != strings.Repeat("中", 100) || remainder.TextTruncated || remainder.Next != nil {
		t.Fatalf("remainder=%+v", remainder)
	}
	var oldest workspaceagent.ProjectWorkContext
	recallProjectWork(t, f, *older.NextHistory, &oldest)
	if len(oldest.Messages) != 1 || oldest.Messages[0].ID != "m0" || oldest.NextHistory != nil {
		t.Fatalf("oldest=%+v", oldest)
	}
}

func TestProjectWorkRecallFollowsSourceTurnWithoutUnrelatedMainMessages(t *testing.T) {
	f := newThreadToolFixture(t)
	f.repo.thread.SourceTurnID = "source"
	addProjectWorkMessage(f, f.turn.ConversationID, "source-message", "source", strings.Repeat("源", 1400), 1)
	addProjectWorkMessage(f, f.turn.ConversationID, "unrelated", "other-turn", "other main decision", 2)
	var result workspaceagent.ProjectWorkContext
	raw := recallProjectWork(t, f, workspaceagent.ProjectWorkRecallArguments{ThreadID: f.repo.thread.ID}, &result)
	if result.Source.Status != "available" || len(result.Source.Messages) != 1 || result.Source.Messages[0].TurnID != "source" || strings.Contains(string(raw), "other main decision") {
		t.Fatalf("wrong source=%s", raw)
	}
	var remainder workspaceagent.ProjectWorkMessageChunk
	recallProjectWork(t, f, *result.Source.Messages[0].Next, &remainder)
	if len([]rune(remainder.Text)) != 200 || remainder.ConversationID != "main" {
		t.Fatalf("source continuation=%+v", remainder)
	}
	if _, err := f.call(t, "project_work_recall__v1", `{"threadId":"thread-a","messageId":"unrelated"}`, "foreign-message"); err == nil {
		t.Fatalf("unrelated main message was exposed: %v", err)
	}
}

func TestProjectWorkRecallReturnsVerifiedDeliveryAndDependencyReferences(t *testing.T) {
	f, _, q := newDispatchFixture(t)
	op, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	f.repo.thread.WorkItemID, f.repo.thread.OperationRevision = q.WorkItemID, q.OperationRevision
	f.repo.thread.Overview = &api.ThreadOverview{LatestDelivery: &api.DeliveryRevision{ID: "delivery", ThreadID: f.repo.thread.ID, Digest: "digest"}}
	// 持久派发原本处于准备阶段；在测试权威中记录受理的 Thread 和已冻结依赖。
	record, _ := f.app.DispatchesForTest().GetDispatch(t.Context(), op.ID)
	record.Operation.ThreadID = f.repo.thread.ID
	record.Operation.Dependencies = []api.WorkItemDependency{{WorkItemID: "upstream", OperationRevision: 2, RequirementsRevision: 1, Condition: "delivery_accepted"}}
	if _, err = f.app.DispatchesForTest().SaveDispatch(t.Context(), record, op.Revision, 0, false); err != nil {
		t.Fatal(err)
	}
	var result workspaceagent.ProjectWorkContext
	recallProjectWork(t, f, workspaceagent.ProjectWorkRecallArguments{ThreadID: f.repo.thread.ID}, &result)
	if result.DispatchStatus != "available" || len(result.Work.References) != 4 {
		t.Fatalf("missing next hops=%+v", result)
	}
	if result.Work.Revision != f.repo.thread.Revision {
		t.Fatalf("recall omitted current Thread revision: got=%d want=%d", result.Work.Revision, f.repo.thread.Revision)
	}
	for _, ref := range result.Work.References {
		if ref.Tool == "project_thread_delivery_get__v1" {
			raw, _ := json.Marshal(ref.Arguments)
			if !strings.Contains(string(raw), `"deliveryId":"delivery"`) || !strings.Contains(string(raw), `"threadId":"thread-a"`) {
				t.Fatal(string(raw))
			}
		}
	}
}

func TestProjectWorkRecallRejectsCrossThreadDeliveryAndConversation(t *testing.T) {
	f := newThreadToolFixture(t)
	f.repo.thread.Overview = &api.ThreadOverview{LatestDelivery: &api.DeliveryRevision{ID: "foreign", ThreadID: "other-thread"}}
	if _, err := f.call(t, "project_work_recall__v1", `{"threadId":"thread-a"}`, "delivery"); err == nil {
		t.Fatalf("foreign delivery exposed: %v", err)
	}
	f.repo.thread.Overview = nil
	f.repo.Mu.Lock()
	c := f.repo.Conversations[f.repo.thread.ID]
	c.ProjectID = "foreign-project"
	f.repo.Conversations[c.ID] = c
	f.repo.Mu.Unlock()
	if _, err := f.call(t, "project_work_recall__v1", `{"threadId":"thread-a"}`, "conversation"); err == nil {
		t.Fatalf("foreign conversation exposed: %v", err)
	}
}

func TestProjectWorkRecallRejectsInvalidHistoryAnchorsAndOffsets(t *testing.T) {
	f := newThreadToolFixture(t)
	addProjectWorkMessage(f, f.repo.thread.ID, "m", "child", "hello", 1)
	for _, input := range []string{`{"threadId":"thread-a","beforeMessageId":"foreign"}`, `{"threadId":"thread-a","messageId":"foreign"}`, `{"threadId":"thread-a","messageId":"m","textOffset":6}`} {
		if _, err := f.call(t, "project_work_recall__v1", input, "invalid"); err == nil {
			t.Fatalf("invalid history selection accepted: %s", input)
		}
	}
}

func TestProjectWorkRecallDiscussionDoesNotRequireExecutionSessionBinding(t *testing.T) {
	f := newThreadToolFixture(t)
	f.repo.thread.Kind = "discussion"
	f.repo.Mu.Lock()
	c := f.repo.Conversations[f.repo.thread.ID]
	c.ThreadID, c.ParentConversationID, c.ProjectRole = "", "", "discussion"
	f.repo.Conversations[c.ID] = c
	f.repo.Mu.Unlock()
	addProjectWorkMessage(f, c.ID, "discussion-message", "discussion-turn", "已讨论的方案", 1)
	var result workspaceagent.ProjectWorkContext
	recallProjectWork(t, f, workspaceagent.ProjectWorkRecallArguments{ThreadID: c.ID}, &result)
	if result.Work.Kind != "discussion" || len(result.Messages) != 1 || result.Messages[0].Text != "已讨论的方案" {
		t.Fatalf("discussion=%+v", result)
	}
}

func TestProjectWorkRecallSerializedBudgetPreservesHistoryContinuation(t *testing.T) {
	f := newThreadToolFixture(t)
	for index := range 12 {
		addProjectWorkMessage(f, f.repo.thread.ID, fmt.Sprintf("m%02d", index), "child", strings.Repeat("\x01", 1201), index)
	}
	f.repo.thread.SourceTurnID = "source"
	addProjectWorkMessage(f, f.turn.ConversationID, "source-a", "source", strings.Repeat("\x01", 1201), 1)
	addProjectWorkMessage(f, f.turn.ConversationID, "source-b", "source", strings.Repeat("\x01", 1201), 2)
	for range 8 {
		f.repo.thread.AcceptanceCriteria = append(f.repo.thread.AcceptanceCriteria, strings.Repeat("\x01", 8000))
	}
	var result workspaceagent.ProjectWorkContext
	raw := recallProjectWork(t, f, workspaceagent.ProjectWorkRecallArguments{ThreadID: f.repo.thread.ID, Limit: 12}, &result)
	if len(raw) > 96<<10 || len(result.Messages) == 0 || len(result.Messages) >= 12 || result.NextHistory == nil || !result.Messages[0].TextTruncated || result.Messages[0].Next == nil {
		t.Fatalf("budget=%d messages=%d", len(raw), len(result.Messages))
	}
}

// 只读来源窗口同样受总预算约束；裁去的旧片段必须可从排他锚点找回，不重复或跳过。
func TestProjectWorkRecallSourceOnlyBudgetPreservesEveryMessage(t *testing.T) {
	f := newThreadToolFixture(t)
	f.repo.thread.SourceTurnID = "source"
	f.repo.thread.Title = strings.Repeat("\x01", 160)
	f.repo.thread.Objective = strings.Repeat("\x01", 600)
	for range 8 {
		f.repo.thread.AcceptanceCriteria = append(f.repo.thread.AcceptanceCriteria, strings.Repeat("\x01", 8000))
	}
	for index := range 12 {
		addProjectWorkMessage(f, f.turn.ConversationID, fmt.Sprintf("source-%02d", index), "source", strings.Repeat("\x01", 1201), index)
	}
	var first workspaceagent.ProjectWorkContext
	raw := recallProjectWork(t, f, workspaceagent.ProjectWorkRecallArguments{ThreadID: f.repo.thread.ID, ReadSource: true, Limit: 12}, &first)
	if len(raw) > 96<<10 || len(first.Messages) != 0 || len(first.Source.Messages) >= 12 || first.Source.NextHistory == nil || !first.Source.NextHistory.ReadSource {
		t.Fatalf("source budget did not paginate: bytes=%d source=%+v", len(raw), first.Source)
	}
	if first.Source.NextHistory.BeforeMessageID != first.Source.Messages[0].ID {
		t.Fatal("source continuation must exclude the first retained message")
	}
	seen := map[string]bool{}
	for _, message := range first.Source.Messages {
		seen[message.ID] = true
	}
	var rest workspaceagent.ProjectWorkContext
	recallProjectWork(t, f, *first.Source.NextHistory, &rest)
	for _, message := range rest.Source.Messages {
		if seen[message.ID] {
			t.Fatalf("source repeated after budget clipping: %s", message.ID)
		}
		seen[message.ID] = true
	}
	if len(seen) != 12 || rest.Source.NextHistory != nil {
		t.Fatalf("source messages lost: count=%d next=%+v", len(seen), rest.Source.NextHistory)
	}
}
