package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type sequenceCaptureWorkspace struct {
	threadWorkspaceStub
	diffTag string
}

func (w *sequenceCaptureWorkspace) CaptureDelivery(_ context.Context, th api.Thread) ([]api.ThreadRepository, error) {
	repos := append([]api.ThreadRepository{}, th.Repositories...)
	for i := range repos {
		repos[i].BaseHead = repos[i].Head
		repos[i].ContentDigest = "content-" + w.diffTag
		repos[i].DiffDigest = "diff-" + w.diffTag
		repos[i].Changed = true
	}
	return repos, nil
}

func bindNextGeneration(t *testing.T, s *Store, th api.Thread, opRev uint64) api.Thread {
	t.Helper()
	res, err := s.ThreadOperation(t.Context(), api.Request{
		Operation: "project.thread.operation", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID,
		Value: encode(api.ThreadOperationBinding{
			WorkItemID: th.WorkItemID, OperationRevision: opRev, Objective: th.Objective,
			AcceptanceCriteria: []string{"tests"}, ExpectedRevision: th.Revision,
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	return res.(api.Thread)
}

func captureLatestDelivery(t *testing.T, s *Store, th api.Thread) api.DeliveryRevision {
	t.Helper()
	res, err := s.ThreadOperation(t.Context(), api.Request{
		Operation: "project.thread.delivery.capture", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID,
		Value: encode(map[string]string{"deliveryId": th.Overview.LatestDelivery.ID}),
	})
	if err != nil {
		t.Fatal(err)
	}
	return res.(api.DeliveryRevision)
}

func TestAutonomousReworkLimitEscalatesAndResetsOnUserReview(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	ws := &sequenceCaptureWorkspace{diffTag: "v1"}
	s.SetThreadWorkspace(ws)

	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "rework-cap", "repo"))
	th = bindThreadFixture(t, s, th, 1)

	for i := 1; i <= maxAutonomousThreadReworks; i++ {
		ws.diffTag = fmt.Sprintf("v%d", i)
		th = completeThreadFixture(t, s, th, fmt.Sprintf("turn-%d", i))
		d := captureLatestDelivery(t, s, th)
		rev, err := s.ThreadOperation(t.Context(), api.Request{
			Operation: "project.thread.review", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID,
			IdempotencyKey: fmt.Sprintf("agent-reject-%d", i),
			Value: encode(api.ThreadReview{
				DeliveryID: d.ID, DeliveryDigest: d.Digest,
				RequirementsRevision: th.RequirementsRevision, ExecutionGeneration: th.ExecutionGeneration,
				Status: api.ThreadReviewRejected, Source: "agent_tool", Note: "继续完善", ExpectedRevision: th.Revision,
			}),
		})
		if err != nil {
			t.Fatalf("reject %d failed: %v", i, err)
		}
		th = bindNextGeneration(t, s, rev.(api.Thread), uint64(i+1))
	}

	ws.diffTag = "v4"
	th = completeThreadFixture(t, s, th, "turn-4")
	d := captureLatestDelivery(t, s, th)
	_, err := s.ThreadOperation(t.Context(), api.Request{
		Operation: "project.thread.review", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID,
		IdempotencyKey: "agent-reject-4",
		Value: encode(api.ThreadReview{
			DeliveryID: d.ID, DeliveryDigest: d.Digest,
			RequirementsRevision: th.RequirementsRevision, ExecutionGeneration: th.ExecutionGeneration,
			Status: api.ThreadReviewRejected, Source: "agent_tool", Note: "第4次拒收", ExpectedRevision: th.Revision,
		}),
	})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict at rework limit, got %v", err)
	}

	// 验证主会话收到了幂等的 project_thread_attention 提醒，且 Overview blocker 归属用户
	detail, err := s.Detail(t.Context(), parent.WorkspaceID, parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	attentionFound := false
	for _, m := range detail.Messages {
		if m.ID == reworkEscalationMessageID(th.ID, d.ID) && m.Action == projectThreadAttentionRequiredAction {
			attentionFound = true
		}
	}
	if !attentionFound {
		t.Fatalf("missing escalation attention message in parent conversation: %+v", detail.Messages)
	}

	overviewThread, err := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	if overviewThread.Overview.BoardColumn != "blocked" || overviewThread.Overview.Blocker == nil || overviewThread.Overview.Blocker.Code != "rework_limit_reached" || overviewThread.Overview.Blocker.Owner != "user" {
		t.Fatalf("unexpected overview after escalation: %+v", overviewThread.Overview)
	}

	// 人工 rejected 不受上限限制，且会重置自主返工计数
	userRejected, err := s.ThreadOperation(t.Context(), api.Request{
		Operation: "project.thread.review", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID,
		IdempotencyKey: "user-reject-reset",
		Value: encode(api.ThreadReview{
			DeliveryID: d.ID, DeliveryDigest: d.Digest,
			RequirementsRevision: th.RequirementsRevision, ExecutionGeneration: th.ExecutionGeneration,
			Status: api.ThreadReviewRejected, Note: "人工介入补充要求", ExpectedRevision: th.Revision,
		}),
	})
	if err != nil {
		t.Fatalf("user reject failed: %v", err)
	}
	th = bindNextGeneration(t, s, userRejected.(api.Thread), 5)
	ws.diffTag = "v5"
	th = completeThreadFixture(t, s, th, "turn-5")
	d5 := captureLatestDelivery(t, s, th)
	if _, err := s.ThreadOperation(t.Context(), api.Request{
		Operation: "project.thread.review", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID,
		IdempotencyKey: "agent-reject-after-user",
		Value: encode(api.ThreadReview{
			DeliveryID: d5.ID, DeliveryDigest: d5.Digest,
			RequirementsRevision: th.RequirementsRevision, ExecutionGeneration: th.ExecutionGeneration,
			Status: api.ThreadReviewRejected, Source: "agent_tool", Note: "人工介入后首次自主拒收", ExpectedRevision: th.Revision,
		}),
	}); err != nil {
		t.Fatalf("agent reject after user reset failed: %v", err)
	}
}

func TestAutonomousReworkBreakerTriggersOnNoDiff(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	ws := &sequenceCaptureWorkspace{diffTag: "same-diff"}
	s.SetThreadWorkspace(ws)

	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "rework-nodiff", "repo"))
	th = bindThreadFixture(t, s, th, 1)
	th = completeThreadFixture(t, s, th, "turn-1")
	d1 := captureLatestDelivery(t, s, th)

	rev1, err := s.ThreadOperation(t.Context(), api.Request{
		Operation: "project.thread.review", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID,
		IdempotencyKey: "nodiff-reject-1",
		Value: encode(api.ThreadReview{
			DeliveryID: d1.ID, DeliveryDigest: d1.Digest,
			RequirementsRevision: th.RequirementsRevision, ExecutionGeneration: th.ExecutionGeneration,
			Status: api.ThreadReviewRejected, Source: "agent_tool", Note: "第1次退回", ExpectedRevision: th.Revision,
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	th = bindNextGeneration(t, s, rev1.(api.Thread), 2)
	th = completeThreadFixture(t, s, th, "turn-2")
	d2 := captureLatestDelivery(t, s, th)

	_, err = s.ThreadOperation(t.Context(), api.Request{
		Operation: "project.thread.review", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID,
		IdempotencyKey: "nodiff-reject-2",
		Value: encode(api.ThreadReview{
			DeliveryID: d2.ID, DeliveryDigest: d2.Digest,
			RequirementsRevision: th.RequirementsRevision, ExecutionGeneration: th.ExecutionGeneration,
			Status: api.ThreadReviewRejected, Source: "agent_tool", Note: "第2次无变化退回", ExpectedRevision: th.Revision,
		}),
	})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on no-diff rework, got %v", err)
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM messages WHERE id=?`, reworkEscalationMessageID(th.ID, d2.ID)).Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected 1 escalation attention message, count=%d err=%v", count, err)
	}
	_ = json.RawMessage(nil)
}
