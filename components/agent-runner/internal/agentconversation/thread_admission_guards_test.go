package agentconversation

import (
	"encoding/json"
	"errors"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"testing"
)

// 封闭命令必须绑定项目、Thread与工作身份；碰撞的稳定键不能封闭另一个Thread。
func TestThreadAdmissionRejectsMalformedScopeAndKeyCollision(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	first := bindThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "closure-first")), 1)
	second := bindThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "closure-second")), 1)
	base := api.Request{Operation: "project.thread.admission.close", WorkspaceID: first.WorkspaceID, ProjectID: first.ProjectID, ConversationID: first.ID, IdempotencyKey: "collision", Value: encode(map[string]any{"workItemId": first.WorkItemID, "operationRevision": 1})}
	for _, tc := range []struct {
		name string
		q    api.Request
		want error
	}{
		{"malformed", func() api.Request { q := base; q.Value = json.RawMessage(`{`); return q }(), ErrInvalid},
		{"missing-key", func() api.Request { q := base; q.IdempotencyKey = ""; return q }(), ErrInvalid},
		{"foreign-project", func() api.Request { q := base; q.ProjectID = "foreign"; return q }(), ErrNotFound},
		{"old-operation", func() api.Request {
			q := base
			q.Value = encode(map[string]any{"workItemId": first.WorkItemID, "operationRevision": 2})
			return q
		}(), ErrConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := s.ThreadOperation(t.Context(), tc.q); !errors.Is(err, tc.want) {
				t.Fatalf("closure=%v", err)
			}
		})
	}
	if _, err := s.ThreadOperation(t.Context(), base); err != nil {
		t.Fatal(err)
	}
	base.ConversationID = second.ID
	if _, err := s.ThreadOperation(t.Context(), base); !errors.Is(err, ErrConflict) {
		t.Fatalf("key collision closed other thread=%v", err)
	}
	in := managedThreadAcceptance(t, s, second, "already-other")
	if _, _, err := s.Accept(t.Context(), in, "accepted-other-key"); err != nil {
		t.Fatal(err)
	}
	base.ConversationID = first.ID
	base.IdempotencyKey = "accepted-other-key"
	if _, err := s.ThreadOperation(t.Context(), base); !errors.Is(err, ErrConflict) {
		t.Fatalf("foreign acceptance closed=%v", err)
	}
}

// 新代次不能借旧代次已经受理的key取得错误Turn作为当前取消证据。
func TestThreadAdmissionRejectsAcceptanceFromOldGeneration(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := bindThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "old-accepted")), 1)
	th = completeThreadFixture(t, s, th, "old-key")
	th = bindThreadFixture(t, s, th, 2)
	q := api.Request{Operation: "project.thread.admission.close", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, IdempotencyKey: "old-key", Value: encode(map[string]any{"workItemId": th.WorkItemID, "operationRevision": th.OperationRevision})}
	if _, err := s.ThreadOperation(t.Context(), q); !errors.Is(err, ErrConflict) {
		t.Fatalf("old acceptance reused=%v", err)
	}
}

// 即使从未受理，持久封闭键也不能跨业务版本重用。
func TestThreadAdmissionClosureIdentityCannotChange(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := bindThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "old-closure")), 1)
	q := api.Request{Operation: "project.thread.admission.close", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, IdempotencyKey: "closed-without-turn", Value: encode(map[string]any{"workItemId": th.WorkItemID, "operationRevision": 1})}
	if _, err := s.ThreadOperation(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	th = bindThreadFixture(t, s, th, 2)
	q.Value = encode(map[string]any{"workItemId": th.WorkItemID, "operationRevision": 2})
	if _, err := s.ThreadOperation(t.Context(), q); !errors.Is(err, ErrConflict) {
		t.Fatalf("closure identity changed=%v", err)
	}
	q.Value = encode(map[string]any{"workItemId": th.WorkItemID, "operationRevision": 1})
	result, err := s.ThreadOperation(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	history := result.(threadAdmissionClosed)
	if !history.Closed || history.ExecutionGeneration != 1 || history.Acceptance != nil {
		t.Fatalf("history became current=%+v", history)
	}
}
