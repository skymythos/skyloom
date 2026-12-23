package agentconversation

import (
	"encoding/json"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func differentThreadSourceReceipts(t *testing.T) (*Store, api.Conversation) {
	t.Helper()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	for _, id := range []string{"old-source", "new-source"} {
		in := fixture(id)
		in.Conversation, in.CreateConversation = parent, false
		in.Message.ConversationID, in.Turn.ConversationID = parent.ID, parent.ID
		a, _, err := s.Accept(t.Context(), in, id)
		if err != nil {
			t.Fatal(err)
		}
		if err = s.Start(t.Context(), parent.WorkspaceID, parent.ID, a.Turn.ID); err != nil {
			t.Fatal(err)
		}
		th := bindThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, id+"-child")), 1)
		child, _, err := s.Accept(t.Context(), managedThreadAcceptance(t, s, th, id), id+"-execution")
		if err != nil {
			t.Fatal(err)
		}
		if err = s.Start(t.Context(), th.WorkspaceID, th.ID, child.Turn.ID); err != nil {
			t.Fatal(err)
		}
		if err = s.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, a.Turn.ID, native.Event{Sequence: 1, Kind: "completed", Text: "已交接"}); err != nil {
			t.Fatal(err)
		}
		if id == "old-source" {
			if err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, child.Turn.ID, native.Event{Sequence: 1, Kind: "failed", Text: "旧工作停止"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.SuperviseProjectThreads(t.Context(), time.Now().Add(threadAttentionAfter+time.Second)); err != nil {
		t.Fatal(err)
	}
	return s, parent
}

// 不同来源轮可能属于先后两个 Root；旧失败回执不能与新监督信号混为一个不可接纳批次。
func TestProjectThreadReceiptsSeparateSourceTurns(t *testing.T) {
	t.Parallel()
	s, parent := differentThreadSourceReceipts(t)
	batches, err := s.PendingCollaboration(t.Context())
	if err != nil || len(batches) != 1 || len(batches[0].Receipts) != 1 || batches[0].Receipts[0].SourceTurnID != "old-source-turn" {
		t.Fatalf("mixed source batch=%+v error=%v", batches, err)
	}
	ack := api.CollaborationAcknowledgement{BatchID: batches[0].ID, ReceiverID: "old-root", ReceiptIDs: []string{batches[0].Receipts[0].ID}}
	if err = s.AcknowledgeCollaboration(t.Context(), parent.WorkspaceID, parent.ID, ack); err != nil {
		t.Fatal(err)
	}
	next, err := s.PendingCollaboration(t.Context())
	if err != nil || len(next) != 1 || len(next[0].Receipts) != 1 || next[0].Receipts[0].Status != "attention_required" || next[0].Receipts[0].SourceTurnID != "new-source-turn" {
		t.Fatalf("new attention blocked=%+v error=%v", next, err)
	}
}

// 升级前已经保存的跨来源批次也须拆分，不能只修复未来新建的批次。
func TestProjectThreadReceiptsRegroupLegacyMixedSourceBatch(t *testing.T) {
	t.Parallel()
	s, parent := differentThreadSourceReceipts(t)
	receipts := storedThreadReceiptFixture(t, s)
	var err error
	batch := api.CollaborationBatch{ID: "legacy-mixed", WorkspaceID: parent.WorkspaceID, ConversationID: parent.ID, Receipts: receipts}
	if _, err = s.db.Exec(`INSERT INTO collaboration_batches(id,conversation,document) VALUES(?,?,?)`, batch.ID, parent.ID, encode(batch)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`UPDATE collaboration_receipts SET batch=?`, batch.ID); err != nil {
		t.Fatal(err)
	}
	grouped, err := s.PendingCollaboration(t.Context())
	if err != nil || len(grouped) != 1 || grouped[0].ID == batch.ID || len(grouped[0].Receipts) != 1 {
		t.Fatalf("legacy mixed batch survived=%+v error=%v", grouped, err)
	}
}

func storedThreadReceiptFixture(t *testing.T, s *Store) []api.CollaborationReceipt {
	t.Helper()
	rows, err := s.db.Query(`SELECT document FROM collaboration_receipts ORDER BY rowid`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	receipts := []api.CollaborationReceipt{}
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var receipt api.CollaborationReceipt
		if err = json.Unmarshal(raw, &receipt); err != nil {
			t.Fatal(err)
		}
		receipts = append(receipts, receipt)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	return receipts
}
