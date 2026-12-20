package agentconversation

import (
	"encoding/json"
	"errors"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"testing"
)

// 不认识的状态、丢失交付和明确返工必须展示原因，不能猜测完成。
func TestThreadOverviewUnknownMissingAndRejected(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := completeThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "projection")), "done")
	d := th.Overview.LatestDelivery
	review := api.Request{Operation: "project.thread.review", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, IdempotencyKey: "reject", Value: encode(api.ThreadReview{DeliveryID: d.ID, DeliveryDigest: d.Digest, Status: api.ThreadReviewRejected, Note: "缺少验证证据", ExpectedRevision: th.Revision})}
	result, err := s.ThreadOperation(t.Context(), review)
	if err != nil {
		t.Fatal(err)
	}
	rejected := result.(api.Thread)
	if rejected.Overview.BoardColumn != "blocked" || rejected.Overview.Blocker.Reason != "缺少验证证据" {
		t.Fatalf("rejected=%+v", rejected.Overview)
	}
	replay, err := s.ThreadOperation(t.Context(), review)
	if err != nil || string(encode(rejected)) != string(encode(replay)) {
		t.Fatalf("review replay=%+v %v", replay, err)
	}
	if _, err = s.db.ExecContext(t.Context(), `UPDATE turns SET document=json_set(document,'$.status','future_status') WHERE id=?`, d.TurnID); err != nil {
		t.Fatal(err)
	}
	unknown, err := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if err != nil || unknown.Overview.ExecutionState != "unknown" || unknown.Overview.BoardColumn != "blocked" {
		t.Fatalf("unknown=%+v %v", unknown.Overview, err)
	}
	if _, err = s.db.ExecContext(t.Context(), `UPDATE turns SET document=json_set(document,'$.status','succeeded') WHERE id=?`, d.TurnID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(t.Context(), `DELETE FROM project_thread_deliveries WHERE thread=?`, th.ID); err != nil {
		t.Fatal(err)
	}
	missing, err := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if err != nil || missing.Overview.Blocker == nil || missing.Overview.Blocker.Code != "missing_delivery" {
		t.Fatalf("missing=%+v %v", missing.Overview, err)
	}
	review.IdempotencyKey = "missing-delivery"
	review.Value = encode(api.ThreadReview{DeliveryID: d.ID, DeliveryDigest: d.Digest, Status: api.ThreadReviewAccepted, Note: "核验", ExpectedRevision: rejected.Revision})
	if _, err = s.ThreadOperation(t.Context(), review); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing delivery accepted=%v", err)
	}
}

func TestThreadOverviewExtractsLinkedTasks(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "linked-tasks"))
	a, _, err := s.Accept(t.Context(), threadAcceptance(t, s, th, "turn-wf"), "turn-wf")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID); err != nil {
		t.Fatal(err)
	}
	events := []native.Event{
		{
			Sequence: 1, Kind: "tool", ToolID: "wf-1", Title: "prepare_workflow__v1", Status: "completed",
			MCP:  &native.MCPToolIdentity{Server: "skymythos-platform", Tool: "prepare_workflow__v1"},
			Data: json.RawMessage(`{"content":"{\"taskId\":\"task-123\",\"title\":\"全量回归任务\",\"status\":\"applied\",\"link\":\"/tasks/task-123\"}"}`),
		},
		{
			Sequence: 2, Kind: "tool", ToolID: "wf-2", Title: "start_workflow__v1", Status: "completed",
			MCP:  &native.MCPToolIdentity{Server: "skymythos-platform", Tool: "start_workflow__v1"},
			Data: json.RawMessage(`{"content":"{\"taskId\":\"task-123\",\"taskStatus\":\"running\",\"link\":\"/tasks/task-123\"}"}`),
		},
		{Sequence: 3, Kind: "completed", Text: "已派发云端任务"},
	}
	for _, ev := range events {
		if err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID, ev); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Overview.LinkedTasks) != 1 || got.Overview.LinkedTasks[0].TaskID != "task-123" || got.Overview.LinkedTasks[0].Status != "running" {
		t.Fatalf("unexpected linkedTasks=%+v", got.Overview.LinkedTasks)
	}
}
