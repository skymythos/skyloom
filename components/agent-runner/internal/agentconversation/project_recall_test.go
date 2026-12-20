package agentconversation

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func recallRPCRequest(project api.Project, parent api.Conversation, q api.ProjectWorkRecallRequest) api.Request {
	q.ParentConversationID = parent.ID
	return api.Request{Operation: api.ProjectWorkRecallOperation, WorkspaceID: project.WorkspaceID, ProjectID: project.ID, Value: encode(q)}
}

func seedRecallMessage(t *testing.T, s *Store, conversation, id, turn, text string, ordinal int) {
	t.Helper()
	at := time.Unix(int64(ordinal), 0).UTC()
	m := api.Message{ID: id, ConversationID: conversation, TurnID: turn, Role: "assistant", Text: text, CreatedAt: at, DeliveredAt: &at}
	if _, err := s.db.ExecContext(t.Context(), `INSERT INTO messages(id,conversation,document,ordinal) VALUES(?,?,?,?)`, id, conversation, encode(m), ordinal); err != nil {
		t.Fatal(err)
	}
}

// 原 get 的消息超过 RPC 上限时失败；typed recall 不读事件，仍能读取并续读1200字片段。
func TestProjectRecallRPCRemainsBoundedAcrossLargeHistory(t *testing.T) {
	t.Parallel()
	f := openProjectGRPCFixture(t, &memberContextExecutor{})
	p, parent, _ := threadFixture(t, f.store)
	th := createThreadFixture(t, f.store, threadCreateRequest(p, parent, "large-history"))
	seedRecallMessage(t, f.store, th.ID, "long-message", "", strings.Repeat("中", 2500), 1)
	seedRecallLargeEvents(t, f.store, th.ID)
	_, err := api.Call(f.ctx, f.client, api.Request{Operation: "get", WorkspaceID: p.WorkspaceID, ConversationID: th.ID})
	if status.Code(err) != codes.ResourceExhausted {
		t.Fatalf("fixture did not cross actual RPC limit: %v", err)
	}
	var page api.ProjectWorkRecallResponse
	f.call(t, recallRPCRequest(p, parent, api.ProjectWorkRecallRequest{ThreadID: th.ID, Limit: 2}), &page)
	if len(page.Messages) != 1 || len([]rune(page.Messages[0].Text)) != 1200 || page.Messages[0].NextTextOffset != 1200 {
		t.Fatalf("bounded RPC page=%+v", page)
	}
	f.call(t, recallRPCRequest(p, parent, api.ProjectWorkRecallRequest{ThreadID: th.ID, MessageID: "long-message", TextOffset: 1200, Limit: 2}), &page)
	if page.Message == nil || len([]rune(page.Message.Text)) != 1200 || page.Message.NextTextOffset != 2400 {
		t.Fatalf("bounded continuation=%+v", page.Message)
	}
}

func seedRecallLargeEvents(t *testing.T, s *Store, conversation string) {
	t.Helper()
	tx, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	for sequence := range 20 {
		event := api.Event{TurnID: "large-turn", Sequence: uint64(sequence), Type: "agent.acp", Data: encode(map[string]string{"kind": "text_delta", "text": strings.Repeat("x", 1<<20)})}
		if _, err = appendEvent(t.Context(), tx, conversation, event); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// 主会话已经结束后创建的 Thread 没有 SourceTurnID；受管子执行仍保存真实来源。
func TestProjectRecallRecoversAcceptedSourceAndPaginatesAllSourceMessages(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	source := parentThreadSource(t, s, parent)
	if err := s.AppendNative(t.Context(), p.WorkspaceID, parent.ID, source.ID, native.Event{Sequence: 1, Kind: "completed", Text: "已交接"}); err != nil {
		t.Fatal(err)
	}
	th := bindThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "source-history")), 1)
	if th.SourceTurnID != "" {
		t.Fatal("fixture incorrectly filled creation source")
	}
	in := threadAcceptance(t, s, th, "child")
	in.ThreadSourceTurnID, in.ThreadWorkItemID, in.ThreadOperationRevision = source.ID, th.WorkItemID, th.OperationRevision
	if _, _, err := s.Accept(t.Context(), in, "source-child"); err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		seedRecallMessage(t, s, parent.ID, fmt.Sprintf("source-%d", i), source.ID, fmt.Sprintf("来源片段%d", i), i+10)
	}
	if _, err := s.db.Exec(`UPDATE messages SET document=json_remove(document,'$.turnId') WHERE id=?`, source.MessageID); err != nil {
		t.Fatal(err)
	}
	q := api.ProjectWorkRecallRequest{ThreadID: th.ID, Limit: 2}
	page, err := s.RecallProjectWork(t.Context(), recallRPCRequest(p, parent, q))
	if err != nil || page.Source == nil || page.Source.Origin != "accepted_turn" || page.Source.TurnID != source.ID || page.Source.BeforeMessageID == "" {
		t.Fatalf("lost durable source: %+v %v", page.Source, err)
	}
	assertRecallSourcePagination(t, s, p, parent, q, page, source.MessageID)
	q.SourceTurnID = "different-source"
	if _, err := s.RecallProjectWork(t.Context(), recallRPCRequest(p, parent, q)); !errors.Is(err, ErrForbidden) {
		t.Fatalf("known source overwritten: %v", err)
	}
}

func assertRecallSourcePagination(t *testing.T, s *Store, p api.Project, parent api.Conversation, q api.ProjectWorkRecallRequest, page api.ProjectWorkRecallResponse, originalMessage string) {
	t.Helper()
	seen := map[string]bool{}
	for {
		for _, message := range page.Source.Messages {
			if seen[message.ID] {
				t.Fatalf("source repeated across pages: %s", message.ID)
			}
			seen[message.ID] = true
		}
		if page.Source.BeforeMessageID == "" {
			break
		}
		q.ReadSource, q.BeforeMessageID = true, page.Source.BeforeMessageID
		var err error
		page, err = s.RecallProjectWork(t.Context(), recallRPCRequest(p, parent, q))
		if err != nil {
			t.Fatal(err)
		}
	}
	if !seen[originalMessage] || len(seen) < 6 {
		t.Fatalf("source window lost messages or legacy source message: %+v", seen)
	}
}

func TestProjectRecallDirectoryProjectsMetadataWithoutFrozenContext(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	for _, id := range []string{"c", "a", "b"} {
		createThreadFixture(t, s, threadCreateRequest(p, parent, id))
	}
	if _, err := s.db.Exec(`UPDATE project_threads SET document=json_set(document,'$.context.project.instructions',?)`, strings.Repeat("私有冻结内容", 50000)); err != nil {
		t.Fatal(err)
	}
	q := api.ProjectWorkRecallRequest{Limit: 2}
	first, err := s.RecallProjectWork(t.Context(), recallRPCRequest(p, parent, q))
	if err != nil || len(first.Items) != 2 || first.Items[0].ID != "a" || first.NextThreadID != "b" {
		t.Fatalf("directory=%+v %v", first, err)
	}
	raw, _ := json.Marshal(first)
	if len(raw) > 12<<10 || strings.Contains(string(raw), "私有冻结内容") {
		t.Fatal("directory transferred frozen context")
	}
	q.AfterThreadID = first.NextThreadID
	second, err := s.RecallProjectWork(t.Context(), recallRPCRequest(p, parent, q))
	if err != nil || len(second.Items) != 1 || second.Items[0].ID != "c" || second.NextThreadID != "" {
		t.Fatalf("directory continuation=%+v %v", second, err)
	}
}
