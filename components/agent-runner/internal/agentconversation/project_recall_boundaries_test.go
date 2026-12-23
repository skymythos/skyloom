package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func recallBoundaryFixture(t *testing.T) (*Store, api.Project, api.Conversation, api.Thread) {
	t.Helper()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "recall-boundary"))
	return s, p, parent, th
}

// 内部读取同样拒绝无效范围和分页参数，不能把非法请求解释成空目录。
func TestProjectRecallRejectsInvalidScopeAndWindowParameters(t *testing.T) {
	t.Parallel()
	s, p, parent, th := recallBoundaryFixture(t)
	for _, change := range []func(*api.Request, *api.ProjectWorkRecallRequest){
		func(r *api.Request, _ *api.ProjectWorkRecallRequest) { r.WorkspaceID = "invalid/workspace" },
		func(_ *api.Request, q *api.ProjectWorkRecallRequest) { q.ParentConversationID = "invalid/parent" },
		func(_ *api.Request, q *api.ProjectWorkRecallRequest) { q.Limit = 0 },
		func(_ *api.Request, q *api.ProjectWorkRecallRequest) { q.Limit = 13 },
		func(_ *api.Request, q *api.ProjectWorkRecallRequest) { q.Query = strings.Repeat("q", 801) },
		func(_ *api.Request, q *api.ProjectWorkRecallRequest) { q.TextOffset = -1 },
		func(_ *api.Request, q *api.ProjectWorkRecallRequest) { q.ThreadID = "invalid/thread" },
		func(_ *api.Request, q *api.ProjectWorkRecallRequest) { q.BeforeMessageID = "invalid/message" },
	} {
		q := api.ProjectWorkRecallRequest{ParentConversationID: parent.ID, ThreadID: th.ID, Limit: 2}
		r := recallRPCRequest(p, parent, q)
		change(&r, &q)
		r.Value = encode(q)
		if _, err := s.RecallProjectWork(t.Context(), r); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid recall became success: %+v %v", q, err)
		}
	}
	r := recallRPCRequest(p, parent, api.ProjectWorkRecallRequest{Limit: 2})
	r.Value = json.RawMessage(`{"broken":`)
	if _, err := s.RecallProjectWork(t.Context(), r); !errors.Is(err, ErrInvalid) {
		t.Fatalf("malformed payload became success: %v", err)
	}
}

// 合法但未知的对象与非法参数分开：没有对应对象应返回 NotFound，不是空工作。
func TestProjectRecallDistinguishesUnknownProjectParentAndThread(t *testing.T) {
	t.Parallel()
	s, p, parent, th := recallBoundaryFixture(t)
	for _, change := range []func(*api.Request, *api.ProjectWorkRecallRequest){
		func(r *api.Request, _ *api.ProjectWorkRecallRequest) { r.ProjectID = "unknown-project" },
		func(_ *api.Request, q *api.ProjectWorkRecallRequest) { q.ParentConversationID = "unknown-parent" },
		func(_ *api.Request, q *api.ProjectWorkRecallRequest) { q.ThreadID = "unknown-thread" },
	} {
		q := api.ProjectWorkRecallRequest{ParentConversationID: parent.ID, ThreadID: th.ID, Limit: 2}
		r := recallRPCRequest(p, parent, q)
		change(&r, &q)
		r.Value = encode(q)
		if _, err := s.RecallProjectWork(t.Context(), r); !errors.Is(err, ErrNotFound) {
			t.Fatalf("unknown object became success or invalid input: %+v %v", r, err)
		}
	}
}

func TestProjectRecallRejectsAnotherConversationAsProjectCoordinator(t *testing.T) {
	t.Parallel()
	s, p, parent, th := recallBoundaryFixture(t)
	other := parent
	other.ID, other.ProjectRole = "other-discussion", "discussion"
	if _, err := s.Prepare(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	request := recallRPCRequest(p, other, api.ProjectWorkRecallRequest{ThreadID: th.ID, Limit: 2})
	if _, err := s.RecallProjectWork(t.Context(), request); !errors.Is(err, ErrForbidden) {
		t.Fatalf("discussion gained main coordinator reads: %v", err)
	}
}

// 目录和精确展开都重新核对持久归属；错误的旧恢复绑定不能跨 owner 或 Project 暴露正文。
func TestProjectRecallRejectsInconsistentOwnerAndConversationBindings(t *testing.T) {
	t.Parallel()
	for _, mutation := range []string{"directory-owner", "thread-owner", "child-project", "child-parent", "child-deleted"} {
		t.Run(mutation, func(t *testing.T) {
			s, p, parent, th := recallBoundaryFixture(t)
			q := api.ProjectWorkRecallRequest{ThreadID: th.ID, Limit: 2}
			want := ErrForbidden
			switch mutation {
			case "directory-owner", "thread-owner":
				if _, err := s.db.Exec(`UPDATE project_threads SET document=json_set(document,'$.context.project.userId','other-owner') WHERE id=?`, th.ID); err != nil {
					t.Fatal(err)
				}
				if mutation == "directory-owner" {
					q.ThreadID = ""
				}
			case "child-project":
				if _, err := s.db.Exec(`UPDATE conversations SET document=json_set(document,'$.projectId','other-project') WHERE id=?`, th.ID); err != nil {
					t.Fatal(err)
				}
				want = ErrNotFound
			case "child-parent":
				if _, err := s.db.Exec(`UPDATE conversations SET document=json_set(document,'$.parentConversationId','other-main') WHERE id=?`, th.ID); err != nil {
					t.Fatal(err)
				}
			case "child-deleted":
				if _, err := s.db.Exec(`UPDATE conversations SET deleted=1 WHERE id=?`, th.ID); err != nil {
					t.Fatal(err)
				}
				want = ErrNotFound
			}
			if _, err := s.RecallProjectWork(t.Context(), recallRPCRequest(p, parent, q)); !errors.Is(err, want) {
				t.Fatalf("invalid persistent binding became readable: %v", err)
			}
		})
	}
}

func TestProjectRecallUnavailableStoreAndCanceledReadRemainErrors(t *testing.T) {
	t.Parallel()
	s, p, parent, th := recallBoundaryFixture(t)
	r := recallRPCRequest(p, parent, api.ProjectWorkRecallRequest{ThreadID: th.ID, Limit: 2})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.RecallProjectWork(ctx, r); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled read became empty state: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecallProjectWork(t.Context(), r); err == nil {
		t.Fatal("closed store became empty state")
	}
}

// 正文存储暂不可用时，轻量元数据仍可读，但正文请求必须明确失败，不能静默丢正文。
func TestProjectRecallMetadataOnlyDoesNotHideUnavailableMessages(t *testing.T) {
	t.Parallel()
	s, p, parent, th := recallBoundaryFixture(t)
	if _, err := s.db.Exec(`DROP TABLE messages`); err != nil {
		t.Fatal(err)
	}
	q := api.ProjectWorkRecallRequest{ThreadID: th.ID, Limit: 2, MetadataOnly: true}
	meta, err := s.RecallProjectWork(t.Context(), recallRPCRequest(p, parent, q))
	if err != nil || meta.Work == nil || meta.Work.ID != th.ID || len(meta.Messages) != 0 {
		t.Fatalf("independent metadata failed: %+v %v", meta, err)
	}
	q.MetadataOnly = false
	if _, err := s.RecallProjectWork(t.Context(), recallRPCRequest(p, parent, q)); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("unavailable messages became absent or empty: %v", err)
	}
}

func TestProjectRecallMessageWindowsRejectForeignAnchorsAndOutOfRangeOffsets(t *testing.T) {
	t.Parallel()
	s, p, parent, th := recallBoundaryFixture(t)
	seedRecallMessage(t, s, th.ID, "visible-message", "", "有效正文", 1)
	for _, q := range []api.ProjectWorkRecallRequest{
		{ThreadID: th.ID, Limit: 2, BeforeMessageID: "unknown-message"},
		{ThreadID: th.ID, Limit: 2, MessageID: "unknown-message"},
		{ThreadID: th.ID, Limit: 2, MessageID: "visible-message", TextOffset: 5},
		{ThreadID: th.ID, Limit: 2, ReadSource: true, MessageID: "visible-message"},
	} {
		if _, err := s.RecallProjectWork(t.Context(), recallRPCRequest(p, parent, q)); err == nil {
			t.Fatalf("invalid window read succeeded: %+v", q)
		}
	}
}

func TestProjectRecallDiscussionAndCompletedDeliveryUseReadOnlyProjections(t *testing.T) {
	t.Parallel()
	s, p, parent, th := recallBoundaryFixture(t)
	discussion := parent
	discussion.ID, discussion.ProjectRole = "recall-discussion", "discussion"
	if _, err := s.Prepare(t.Context(), discussion); err != nil {
		t.Fatal(err)
	}
	page, err := s.RecallProjectWork(t.Context(), recallRPCRequest(p, parent, api.ProjectWorkRecallRequest{ThreadID: discussion.ID, MetadataOnly: true, Limit: 2}))
	if err != nil || page.Work == nil || page.Work.Kind != "discussion" {
		t.Fatalf("discussion required an execution session: %+v %v", page, err)
	}
	in := threadAcceptance(t, s, th, "delivery")
	accepted, _, err := s.Accept(t.Context(), in, "recall-delivery")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), p.WorkspaceID, th.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendNative(t.Context(), p.WorkspaceID, th.ID, accepted.Turn.ID, native.Event{Sequence: 1, Kind: "completed", Text: "已形成交付"}); err != nil {
		t.Fatal(err)
	}
	page, err = s.RecallProjectWork(t.Context(), recallRPCRequest(p, parent, api.ProjectWorkRecallRequest{ThreadID: th.ID, MetadataOnly: true, Limit: 2}))
	if err != nil || page.Work == nil || page.Work.LatestDeliveryID == "" || page.Work.ReviewStatus != api.ThreadReviewPending {
		t.Fatalf("read lost delivery or accepted it implicitly: %+v %v", page, err)
	}
}
