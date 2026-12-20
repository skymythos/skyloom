package agentconversation

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

func supervisionFixture(t *testing.T) (*Store, api.Thread, api.Turn, time.Time) {
	t.Helper()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := bindThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "supervised")), 1)
	in := managedThreadAcceptance(t, s, th, "running")
	a, _, err := s.Accept(t.Context(), in, "running")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, in.ThreadSourceTurnID, native.Event{Sequence: 1, Kind: "completed", Text: "已交接"}); err != nil {
		t.Fatal(err)
	}
	th, err = s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	return s, th, a.Turn, th.Overview.Progress.OccurredAt.Add(threadAttentionAfter)
}

func attentionCount(t *testing.T, s *Store) int {
	t.Helper()
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM collaboration_receipts WHERE json_extract(document,'$.status')='attention_required'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// 长任务的 token、心跳不会重置进展；监督只产生诊断回执，不取消、不重跑、不验收。
func TestThreadSupervisionWakesMainOnceAndSurvivesRestart(t *testing.T) {
	t.Parallel()
	s, th, turn, now := supervisionFixture(t)
	if err := s.SuperviseProjectThreads(t.Context(), now.Add(-time.Nanosecond)); err != nil {
		t.Fatal(err)
	}
	if got := attentionCount(t, s); got != 0 {
		t.Fatalf("early attention=%d", got)
	}
	for i, kind := range []string{"text_delta", "heartbeat"} {
		if err := s.AppendNative(t.Context(), th.WorkspaceID, th.ID, turn.ID, native.Event{Sequence: uint64(i + 1), Kind: kind, Text: "仍有输出"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SuperviseProjectThreads(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	batch, err := s.PendingCollaboration(t.Context())
	if err != nil || len(batch) != 1 || len(batch[0].Receipts) != 1 {
		t.Fatalf("attention batch=%+v %v", batch, err)
	}
	r := batch[0].Receipts[0]
	if r.Status != "attention_required" || r.Attention == nil || r.Attention.ProgressRef != th.Overview.Progress.SourceRef || r.InvocationID != turn.ID {
		t.Fatalf("wrong evidence=%+v", r)
	}
	current, err := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if err != nil || current.Overview.ExecutionState != "running" || current.ReviewStatus != api.ThreadReviewPending || current.Overview.LatestDelivery != nil {
		t.Fatalf("supervision mutated execution=%+v %v", current, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(s.root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := reopened.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err = reopened.SuperviseProjectThreads(t.Context(), now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	again, err := reopened.PendingCollaboration(t.Context())
	if err != nil || len(again) != 1 || again[0].ID != batch[0].ID || attentionCount(t, reopened) != 1 {
		t.Fatalf("restart repeated attention=%+v %v", again, err)
	}
}

// 已积压的监督信号在任务终态、进展变化或边界变化后必须失效。
func TestThreadSupervisionSuppressesObsoleteSignals(t *testing.T) {
	t.Parallel()
	for _, mutation := range []string{"completed", "question", "permission", "archived", "project_archived", "cleaning", "generation", "source_canceled", "context_reset", "plan", "parent_proposal", "child_proposal"} {
		t.Run(mutation, func(t *testing.T) {
			s, th, turn, now := supervisionFixture(t)
			if err := s.SuperviseProjectThreads(t.Context(), now); err != nil {
				t.Fatal(err)
			}
			if pending, err := s.PendingCollaboration(t.Context()); err != nil || len(pending) != 1 {
				t.Fatalf("initial signal=%+v %v", pending, err)
			}
			mutateSupervisionFixture(t, s, th, turn, mutation)
			if err := s.SuperviseProjectThreads(t.Context(), now.Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			pending, err := s.PendingCollaboration(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			for _, batch := range pending {
				for _, receipt := range batch.Receipts {
					if receipt.Status == "attention_required" {
						t.Fatalf("obsolete signal=%+v", receipt)
					}
				}
			}
			if attentionCount(t, s) != 1 {
				t.Fatal("invalid task generated additional attention")
			}
		})
	}
}

func mutateSupervisionFixture(t *testing.T, s *Store, th api.Thread, turn api.Turn, mutation string) {
	t.Helper()
	var err error
	switch mutation {
	case "completed", "question":
		err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, turn.ID, native.Event{Sequence: 1, Kind: mutation, Text: "状态已变化"})
	case "permission":
		err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, turn.ID, native.Event{Sequence: 1, Kind: "permission", Permission: &native.Permission{ID: "pending", Title: "需要批准"}})
	case "archived":
		_, err = s.db.Exec(`UPDATE project_threads SET document=json_set(document,'$.archived',json('true')) WHERE id=?`, th.ID)
	case "project_archived":
		_, err = s.db.Exec(`UPDATE projects SET archived=1,document=json_set(document,'$.archived',json('true')) WHERE id=?`, th.ProjectID)
	case "cleaning":
		_, err = s.db.Exec(`UPDATE project_threads SET state='cleaning',document=json_set(document,'$.state','cleaning') WHERE id=?`, th.ID)
	case "generation":
		_, err = s.db.Exec(`UPDATE project_threads SET document=json_set(document,'$.executionGeneration',2) WHERE id=?`, th.ID)
	case "source_canceled":
		_, err = s.db.Exec(`UPDATE turns SET status='canceled',document=json_set(document,'$.status','canceled') WHERE id=?`, turn.ThreadSourceTurnID)
	case "context_reset":
		_, err = s.db.Exec(`UPDATE conversations SET document=json_set(document,'$.contextStartAt',?) WHERE id=?`, time.Now().Add(time.Hour).UTC().Format(time.RFC3339Nano), th.ParentConversationID)
	case "plan":
		_, err = s.db.Exec(`UPDATE turns SET document=json_set(document,'$.workMode','plan') WHERE id=?`, turn.ThreadSourceTurnID)
	case "parent_proposal", "child_proposal":
		conversation := th.ParentConversationID
		if mutation == "child_proposal" {
			conversation = th.ID
		}
		_, err = s.db.Exec(`INSERT INTO collaboration(id,conversation,kind,revision,document) VALUES('pending-proposal',?,'proposal',1,?)`, conversation, encode(map[string]string{"status": "pending"}))
	default:
		t.Fatalf("unknown mutation=%s", mutation)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// 用户问题、授权等待和归档先于监督准入；等待解除后才允许诊断长任务。
func TestThreadSupervisionSkipsBlockedTasks(t *testing.T) {
	t.Parallel()
	for _, mutation := range []string{"question", "permission", "archived", "project_archived", "cleaning", "generation", "source_canceled", "context_reset", "plan", "parent_proposal", "child_proposal"} {
		t.Run(mutation, func(t *testing.T) {
			s, th, turn, now := supervisionFixture(t)
			mutateSupervisionFixture(t, s, th, turn, mutation)
			if err := s.SuperviseProjectThreads(t.Context(), now); err != nil {
				t.Fatal(err)
			}
			if got := attentionCount(t, s); got != 0 {
				t.Fatalf("blocked attention=%d", got)
			}
		})
	}
	s, th, turn, now := supervisionFixture(t)
	_, err := s.CreateQuestion(t.Context(), uq.CreateRequest{QuestionID: "supervision-question", IdempotencyKey: "supervision-question", WorkspaceID: th.WorkspaceID, ConversationID: th.ID, TurnID: turn.ID, Message: "请确认", Schema: questionSchema, WaitOwnerInstance: "runner"})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SuperviseProjectThreads(t.Context(), now); err != nil || attentionCount(t, s) != 0 {
		t.Fatalf("structured question was supervised: %v", err)
	}
}

// 混合批次中旧监督失效后，保留其他真实结果并重组，不能反复返回不能受理的旧批次。
func TestThreadSupervisionRegroupsSavedMixedBatch(t *testing.T) {
	t.Parallel()
	s, th, turn, now := supervisionFixture(t)
	if err := s.SuperviseProjectThreads(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	other := api.CollaborationReceipt{Kind: "project_thread", ID: "other-receipt", WorkspaceID: th.WorkspaceID, ConversationID: th.ParentConversationID, SessionID: th.ID, InvocationID: turn.ID, SourceTurnID: turn.ThreadSourceTurnID, WorkItemID: th.WorkItemID, RequirementsRevision: th.RequirementsRevision, ExecutionGeneration: th.ExecutionGeneration, Status: "input_required", CreatedAt: now}
	if _, err := s.db.Exec(`INSERT INTO collaboration_receipts(id,conversation,document) VALUES(?,?,?)`, other.ID, other.ConversationID, encode(other)); err != nil {
		t.Fatal(err)
	}
	before, err := s.PendingCollaboration(t.Context())
	if err != nil || len(before) != 1 || len(before[0].Receipts) != 2 {
		t.Fatalf("before=%+v %v", before, err)
	}
	mutateSupervisionFixture(t, s, th, turn, "question")
	after, err := s.PendingCollaboration(t.Context())
	if err != nil || len(after) != 1 || after[0].ID == before[0].ID {
		t.Fatalf("after=%+v %v", after, err)
	}
	for _, receipt := range after[0].Receipts {
		if receipt.Status == "attention_required" {
			t.Fatal("suppressed signal survived regroup")
		}
	}
}

// 观察时刻无效或证据损坏必须显式失败，不能伪造一次成功扫描。
func TestThreadSupervisionRejectsInvalidClockAndCorruptProgress(t *testing.T) {
	t.Parallel()
	s, th, turn, now := supervisionFixture(t)
	if err := s.SuperviseProjectThreads(t.Context(), time.Time{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("zero clock=%v", err)
	}
	if _, err := s.db.Exec(`UPDATE events SET document=? WHERE turn=? AND json_extract(document,'$.type')='turn.running'`, []byte("{"), turn.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SuperviseProjectThreads(t.Context(), now); err == nil {
		t.Fatal("corrupt progress silently accepted")
	}
	if attentionCount(t, s) != 0 {
		t.Fatalf("corrupt task=%s generated attention", th.ID)
	}
}

// 一页之外的工作也必须获得监督；扫描游标跨调用推进，不被前页的重复信号饿死。
func TestThreadSupervisionScansBeyondFirstPage(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	for i := range threadSupervisionPage + 1 {
		id := fmt.Sprintf("paged-%03d", i)
		th := bindThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, id)), 1)
		in := managedThreadAcceptance(t, s, th, id)
		a, _, err := s.Accept(t.Context(), in, id)
		if err != nil {
			t.Fatal(err)
		}
		if err = s.Start(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Add(threadAttentionAfter + time.Second)
	if err := s.SuperviseProjectThreads(t.Context(), now); err != nil || attentionCount(t, s) != threadSupervisionPage {
		t.Fatalf("first page: %v", err)
	}
	if err := s.SuperviseProjectThreads(t.Context(), now); err != nil || attentionCount(t, s) != threadSupervisionPage+1 {
		t.Fatalf("second page: %v", err)
	}
	if err := s.SuperviseProjectThreads(t.Context(), now.Add(time.Hour)); err != nil || attentionCount(t, s) != threadSupervisionPage+1 {
		t.Fatalf("loop repeated signals: %v", err)
	}
	var saved []byte
	if err := s.db.QueryRow(`SELECT document FROM collaboration_receipts LIMIT 1`).Scan(&saved); err != nil || !json.Valid(saved) {
		t.Fatalf("receipt not persisted=%s %v", saved, err)
	}
}
