package agentconversation

import (
	"errors"
	"fmt"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"testing"
)

// 当前交付仍有未知或活动执行时，验收不能只信最后成功的消息。
func TestThreadReviewRejectsUnknownAndActiveExecution(t *testing.T) {
	t.Parallel()
	for _, unknown := range []bool{false, true} {
		t.Run(fmt.Sprint(unknown), func(t *testing.T) {
			s := openTest(t)
			p, parent, _ := threadFixture(t, s)
			th := completeThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "review-guard")), "first")
			d := th.Overview.LatestDelivery
			if unknown {
				if _, err := s.db.ExecContext(t.Context(), `UPDATE turns SET document=json_set(document,'$.status','unknown') WHERE id=?`, d.TurnID); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, _, err := s.Accept(t.Context(), threadAcceptance(t, s, th, "queued"), "queued"); err != nil {
					t.Fatal(err)
				}
			}
			q := api.Request{Operation: "project.thread.review", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, IdempotencyKey: "guard-review", Value: encode(api.ThreadReview{Status: api.ThreadReviewAccepted, Note: "已审阅", ExpectedRevision: th.Revision, DeliveryID: d.ID, DeliveryDigest: d.Digest})}
			if _, err := s.ThreadOperation(t.Context(), q); !errors.Is(err, ErrActive) && !errors.Is(err, ErrConflict) {
				t.Fatalf("unsettled review accepted=%v", err)
			}
		})
	}
}

// 恢复中的准备与清理意图仍拥有目录，不可用逻辑归档绕开其生命周期。
func TestThreadArchiveRejectsPreparingAndCleaning(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "archive-preparing"))
	for _, state := range []api.ThreadState{api.ThreadPreparing, api.ThreadCleaning} {
		if _, err := s.db.ExecContext(t.Context(), `UPDATE project_threads SET state=?,document=json_set(document,'$.state',?) WHERE id=?`, state, state, th.ID); err != nil {
			t.Fatal(err)
		}
		q := api.Request{Operation: "project.thread.archive", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, IdempotencyKey: string(state), Value: encode(map[string]any{"archived": true, "expectedRevision": th.Revision})}
		if _, err := s.ThreadOperation(t.Context(), q); !errors.Is(err, ErrConflict) {
			t.Fatalf("archived %s=%v", state, err)
		}
	}
}

func TestThreadReviewBlocksAgentAcceptingRepositoryChangesButAllowsUserAndReadOnly(t *testing.T) {
	t.Parallel()
	t.Run("agent-blocks-code-changes", func(t *testing.T) {
		s := openTest(t)
		p, parent, _ := threadFixture(t, s)
		s.SetThreadWorkspace(&capturingThreadWorkspace{changed: true})
		th := createThreadFixture(t, s, threadCreateRequest(p, parent, "agent-code", "repo"))
		th = completeThreadFixture(t, s, th, "first")
		captured, err := s.ThreadOperation(t.Context(), api.Request{
			Operation: "project.thread.delivery.capture", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID,
			Value: encode(map[string]string{"deliveryId": th.Overview.LatestDelivery.ID}),
		})
		if err != nil {
			t.Fatal(err)
		}
		d := captured.(api.DeliveryRevision)
		// Agent 工具不可替用户 accept 有代码变更的交付
		_, err = s.ThreadOperation(t.Context(), api.Request{
			Operation: "project.thread.review", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, IdempotencyKey: "agent-accept",
			Value: encode(api.ThreadReview{DeliveryID: d.ID, DeliveryDigest: d.Digest, Status: api.ThreadReviewAccepted, Source: "agent_tool", ExpectedRevision: th.Revision}),
		})
		if !errors.Is(err, ErrForbidden) {
			t.Fatalf("expected ErrForbidden for agent_tool accept on code changes, got %v", err)
		}
		// Agent 工具仍可 rejected 退回返工
		rejected, err := s.ThreadOperation(t.Context(), api.Request{
			Operation: "project.thread.review", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, IdempotencyKey: "agent-reject",
			Value: encode(api.ThreadReview{DeliveryID: d.ID, DeliveryDigest: d.Digest, Status: api.ThreadReviewRejected, Source: "agent_tool", Note: "缺少边界测试", ExpectedRevision: th.Revision}),
		})
		if err != nil {
			t.Fatalf("agent_tool reject failed: %v", err)
		}
		// 人工入口仍可 accept 有代码变更的交付
		thAfterReject := rejected.(api.Thread)
		if _, err := s.ThreadOperation(t.Context(), api.Request{
			Operation: "project.thread.review", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, IdempotencyKey: "user-accept",
			Value: encode(api.ThreadReview{DeliveryID: d.ID, DeliveryDigest: d.Digest, Status: api.ThreadReviewAccepted, ExpectedRevision: thAfterReject.Revision}),
		}); err != nil {
			t.Fatalf("user accept failed: %v", err)
		}
	})

	t.Run("agent-allows-readonly-delivery", func(t *testing.T) {
		s := openTest(t)
		p, parent, _ := threadFixture(t, s)
		s.SetThreadWorkspace(&capturingThreadWorkspace{changed: false})
		th := createThreadFixture(t, s, threadCreateRequest(p, parent, "agent-ro", "repo"))
		th = completeThreadFixture(t, s, th, "first")
		captured, err := s.ThreadOperation(t.Context(), api.Request{
			Operation: "project.thread.delivery.capture", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID,
			Value: encode(map[string]string{"deliveryId": th.Overview.LatestDelivery.ID}),
		})
		if err != nil {
			t.Fatal(err)
		}
		d := captured.(api.DeliveryRevision)
		if _, err := s.ThreadOperation(t.Context(), api.Request{
			Operation: "project.thread.review", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, IdempotencyKey: "agent-ro-accept",
			Value: encode(api.ThreadReview{DeliveryID: d.ID, DeliveryDigest: d.Digest, Status: api.ThreadReviewAccepted, Source: "agent_tool", ExpectedRevision: th.Revision}),
		}); err != nil {
			t.Fatalf("agent_tool accept read-only failed: %v", err)
		}
	})
}
