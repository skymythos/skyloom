package agentconversation

import (
	"database/sql"
	"fmt"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLearningExcerptPreservesUTF8WithinModelBudget(t *testing.T) {
	t.Parallel()
	value := strings.Repeat("界", 3000)
	user := learningExcerpt(value, 3000)
	assistant := learningExcerpt(value, 4500)
	if len(user) > 3000 || len(assistant) > 4500 || !utf8.ValidString(user) || !utf8.ValidString(assistant) {
		t.Fatalf("excerpt lengths=%d/%d valid=%t/%t", len(user), len(assistant), utf8.ValidString(user), utf8.ValidString(assistant))
	}
}

func TestOpenMigratesExistingLearningOutboxForFairPolling(t *testing.T) {
	t.Parallel()
	root := canonicalTemp(t)
	db, err := sql.Open("sqlite", filepath.Join(root, "conversations.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`CREATE TABLE learning_outbox (turn TEXT PRIMARY KEY REFERENCES turns(id),delivered INTEGER NOT NULL DEFAULT 0)`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`CREATE TABLE metadata (key TEXT PRIMARY KEY,value TEXT NOT NULL); INSERT INTO metadata(key,value) VALUES('owner','owner')`); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var columns int
	if err = s.db.QueryRow(`SELECT count(*) FROM pragma_table_info('learning_outbox') WHERE name='polled_at'`).Scan(&columns); err != nil || columns != 1 {
		t.Fatalf("polled_at migration columns=%d err=%v", columns, err)
	}
}

func TestPendingLearningRotatesPastTwentyUnacknowledgedSources(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	for i := 0; i < 21; i++ {
		q := fixture(fmt.Sprintf("learning-%02d", i))
		if _, _, err := s.Accept(t.Context(), q, q.Conversation.ID); err != nil {
			t.Fatal(err)
		}
		if err := s.Start(t.Context(), "workspace", q.Conversation.ID, q.Turn.ID); err != nil {
			t.Fatal(err)
		}
		if err := s.AppendNative(t.Context(), "workspace", q.Conversation.ID, q.Turn.ID, native.Event{Sequence: 1, Kind: "completed", Text: "完成"}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := s.PendingLearning(t.Context())
	if err != nil || len(first) != 20 {
		t.Fatalf("first=%d err=%v", len(first), err)
	}
	second, err := s.PendingLearning(t.Context())
	if err != nil || len(second) != 20 {
		t.Fatalf("second=%d err=%v", len(second), err)
	}
	found := false
	for _, source := range second {
		if source.ConversationID == "learning-20" {
			found = true
		}
	}
	if !found {
		t.Fatalf("21st source starved: %+v", second)
	}
}

func TestCompletedTurnQueuesOnlyLearningReference(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := fixture("learning")
	ctx := t.Context()
	if _, _, err := s.Accept(ctx, q, "learning-key"); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(ctx, q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendNative(ctx, q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID, native.Event{Sequence: 1, Kind: "completed", Text: "可复用的经验"}); err != nil {
		t.Fatal(err)
	}
	pending, err := s.PendingLearning(ctx)
	if err != nil || len(pending) != 1 || pending[0].TurnID != q.Turn.ID {
		t.Fatalf("pending=%+v err=%v", pending, err)
	}
	text, err := s.LearningText(ctx, "workspace", q.Conversation.ID, q.Turn.ID)
	if err != nil || !strings.Contains(text, "可复用的经验") || !strings.Contains(text, q.Message.Text) {
		t.Fatalf("text=%q err=%v", text, err)
	}
	if _, err = s.LearningText(ctx, "other", q.Conversation.ID, q.Turn.ID); err == nil {
		t.Fatal("cross workspace read")
	}
	if err = s.CompleteLearning(ctx, "workspace", q.Conversation.ID, q.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.CompleteLearning(ctx, "workspace", q.Conversation.ID, q.Turn.ID); err != nil {
		t.Fatal(err)
	}
	pending, err = s.PendingLearning(ctx)
	if err != nil || len(pending) != 0 {
		t.Fatalf("pending=%+v err=%v", pending, err)
	}
	// 表中只有 turn 引用及投递位，不保存请求或回复文本。
	var schema string
	if err = s.db.QueryRow(`SELECT sql FROM sqlite_master WHERE name='learning_outbox'`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(schema, "document") || strings.Contains(schema, "text TEXT") {
		t.Fatal(schema)
	}
}

func TestFailedTurnQueuesEvidenceButDeletedConversationDoesNot(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := fixture("failed-learning")
	ctx := t.Context()
	if _, _, err := s.Accept(ctx, q, "failed-learning-key"); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(ctx, "workspace", q.Conversation.ID, q.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.AppendNative(ctx, "workspace", q.Conversation.ID, q.Turn.ID, native.Event{Sequence: 1, Kind: "failed", Text: "failed"}); err != nil {
		t.Fatal(err)
	}
	pending, err := s.PendingLearning(ctx)
	if err != nil || len(pending) != 1 || pending[0].TurnID != q.Turn.ID {
		t.Fatalf("pending=%+v err=%v", pending, err)
	}
	text, err := s.LearningText(ctx, "workspace", q.Conversation.ID, q.Turn.ID)
	if err != nil || !strings.Contains(text, "Outcome: failed") || !strings.Contains(text, "Failure: runtime_failed failed") {
		t.Fatalf("failure evidence: %q %v", text, err)
	}
	if err = s.Delete(ctx, "workspace", q.Conversation.ID); err != nil {
		t.Fatal(err)
	}
	pending, err = s.PendingLearning(ctx)
	if err != nil || len(pending) != 0 {
		t.Fatalf("deleted pending=%+v err=%v", pending, err)
	}
}

func TestCanceledTurnQueuesEvidenceOnceWithoutSuccessClaim(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := fixture("cancelled-learning")
	ctx := t.Context()
	accepted, _, err := s.Accept(ctx, q, "cancelled-learning-key")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Cancel(ctx, "workspace", q.Conversation.ID, q.Turn.ID, accepted.Turn.Revision); err != nil {
		t.Fatal(err)
	}
	pending, err := s.PendingLearning(ctx)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending=%+v %v", pending, err)
	}
	text, err := s.LearningText(ctx, "workspace", q.Conversation.ID, q.Turn.ID)
	if err != nil || !strings.Contains(text, "Outcome: canceled") {
		t.Fatalf("evidence=%q %v", text, err)
	}
}
