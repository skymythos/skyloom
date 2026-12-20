package agentconversation

import (
	"encoding/json"
	"errors"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"testing"
)

// 损坏、跨代次和跨工作项请求必须无副作用拒绝，不能覆盖已绑定工作。
func TestThreadDispatchOperationGuards(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "guards"))
	q := api.Request{Operation: "project.thread.operation", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID}
	for _, raw := range []json.RawMessage{json.RawMessage(`{`), encode(api.ThreadOperationBinding{WorkItemID: "work", OperationRevision: 1})} {
		q.Value = raw
		if _, err := s.ThreadOperation(t.Context(), q); !errors.Is(err, ErrInvalid) {
			t.Fatalf("bad operation=%v", err)
		}
	}
	th = bindThreadFixture(t, s, th, 1)
	for _, in := range []api.ThreadOperationBinding{
		{WorkItemID: th.WorkItemID, OperationRevision: 1, Objective: "不同内容", ExpectedRevision: th.Revision},
		{WorkItemID: th.WorkItemID, OperationRevision: 2, Objective: "目标", ExpectedRevision: th.Revision + 1},
		{WorkItemID: "other-work", OperationRevision: 2, Objective: "目标", ExpectedRevision: th.Revision},
	} {
		q.Value = encode(in)
		if _, err := s.ThreadOperation(t.Context(), q); !errors.Is(err, ErrConflict) {
			t.Fatalf("changed operation=%v", err)
		}
	}
	q.Operation = "project.thread.archive"
	q.IdempotencyKey = "bad-archive"
	q.Value = encode(map[string]any{"archived": true, "expectedRevision": th.Revision})
	q.ExpectedRevision = th.Revision + 1
	if _, err := s.ThreadOperation(t.Context(), q); !errors.Is(err, ErrInvalid) {
		t.Fatalf("revision mismatch=%v", err)
	}
	q.ExpectedRevision = th.Revision
	q.Value = json.RawMessage(`{"archived":true}`)
	if _, err := s.ThreadOperation(t.Context(), q); err != nil {
		t.Fatal(err)
	}
}

// 缺少仓库采集能力或指定未知交付时明确失败；不能返回空证据作为成功。
func TestThreadDeliveryCaptureGuards(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := completeThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "capture-guard", "repo")), "done")
	q := api.Request{Operation: "project.thread.delivery.capture", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID}
	if _, err := s.ThreadOperation(t.Context(), q); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unsupported capture=%v", err)
	}
	q.Value = json.RawMessage(`{`)
	if _, err := s.ThreadOperation(t.Context(), q); !errors.Is(err, ErrInvalid) {
		t.Fatalf("malformed capture=%v", err)
	}
	q.Value = encode(map[string]string{"deliveryId": "missing"})
	if _, err := s.ThreadOperation(t.Context(), q); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing capture=%v", err)
	}
	q.ConversationID = "missing"
	if _, err := s.ThreadOperation(t.Context(), q); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing thread=%v", err)
	}
}
