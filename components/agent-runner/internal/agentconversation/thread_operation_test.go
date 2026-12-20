package agentconversation

import (
	"errors"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"testing"
)

func bindThreadFixture(t *testing.T, s *Store, th api.Thread, revision uint64) api.Thread {
	t.Helper()
	q := api.Request{Operation: "project.thread.operation", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, Value: encode(api.ThreadOperationBinding{WorkItemID: "work-item", OperationRevision: revision, Objective: "目标", AcceptanceCriteria: []string{"验证结果"}, ExpectedRevision: th.Revision})}
	result, err := s.ThreadOperation(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	return result.(api.Thread)
}

// 新代次必须使旧交付失效；重放同一业务操作不能再次增加代次。
func TestThreadOperationGenerationAndDeliveryBinding(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	project, parent, _ := threadFixture(t, s)
	th := createThreadFixture(t, s, threadCreateRequest(project, parent, "generation"))
	th = bindThreadFixture(t, s, th, 1)
	replay := bindThreadFixture(t, s, th, 1)
	if replay.ExecutionGeneration != 1 || replay.Revision != th.Revision {
		t.Fatalf("replay=%+v", replay)
	}
	a, _, err := s.Accept(t.Context(), managedThreadAcceptance(t, s, th, "one"), "one")
	if err != nil {
		t.Fatal(err)
	}
	if a.Turn.ExecutionGeneration != 1 || a.Turn.WorkItemID != "work-item" {
		t.Fatalf("binding=%+v", a.Turn)
	}
	if err = s.Start(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendNative(t.Context(), th.WorkspaceID, th.ID, a.Turn.ID, native.Event{Sequence: 1, Kind: "completed", Text: "测试都通过"}); err != nil {
		t.Fatal(err)
	}
	th, _ = s.Thread(t.Context(), th.WorkspaceID, th.ID)
	d := th.Overview.LatestDelivery
	if d == nil || len(d.Verification) != 1 || d.Verification[0].Name != "execution" || d.Verification[0].Status != "passed" || th.Overview.BoardColumn != "review" {
		t.Fatalf("delivery=%+v", d)
	}
	th = bindThreadFixture(t, s, th, 2)
	if th.ExecutionGeneration != 2 {
		t.Fatalf("generation=%d", th.ExecutionGeneration)
	}
	th, _ = s.Thread(t.Context(), th.WorkspaceID, th.ID)
	if th.Overview.LatestDelivery != nil || th.Overview.BoardColumn != "todo" {
		t.Fatalf("stale delivery=%+v", th.Overview)
	}
	q := api.Request{Operation: "project.thread.review", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, IdempotencyKey: "old-review", Value: encode(api.ThreadReview{Status: api.ThreadReviewAccepted, Note: "核对旧交付", ExpectedRevision: th.Revision, DeliveryID: d.ID, DeliveryDigest: d.Digest, ExecutionGeneration: 1, RequirementsRevision: 1})}
	if _, err = s.ThreadOperation(t.Context(), q); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale review=%v", err)
	}
}

// 显式空列表与省略的含义不同，不能将选择子集替换成项目全集。
func TestThreadExplicitRepositorySelection(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	project, parent, _ := threadFixture(t, s)
	project.Repositories = []api.RepositoryBinding{{Directory: "one"}, {Directory: "two"}}
	if _, err := s.db.ExecContext(t.Context(), `UPDATE projects SET document=? WHERE id=?`, encode(project), project.ID); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id       string
		selected []string
		want     int
	}{{"inherited", nil, 2}, {"empty", []string{}, 0}, {"subset", []string{"two"}, 1}} {
		q := threadCreateRequest(project, parent, tc.id)
		q.Value = encode(api.ThreadCreate{ParentConversationID: parent.ID, Title: "范围", Objective: "验证选择", Repositories: tc.selected})
		th := createThreadFixture(t, s, q)
		if len(th.Repositories) != tc.want {
			t.Fatalf("%s repositories=%+v", tc.id, th.Repositories)
		}
	}
	if associatedThreadRepositories(project, []string{"unknown"}) {
		t.Fatal("unbound repository accepted")
	}
}

// 逻辑归档可恢复，同键重试返回同一决定，同键变更内容必须冲突。
func TestThreadArchiveRestoreAndReplay(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := createThreadFixture(t, s, threadCreateRequest(p, parent, "archive"))
	q := api.Request{Operation: "project.thread.archive", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, IdempotencyKey: "archive", Value: encode(map[string]any{"archived": true, "expectedRevision": th.Revision})}
	result, err := s.ThreadOperation(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	archived := result.(api.Thread)
	if !archived.Archived {
		t.Fatal("not archived")
	}
	if replay, e := s.ThreadOperation(t.Context(), q); e != nil || replay.(api.Thread).Revision != archived.Revision {
		t.Fatalf("archive replay=%+v %v", replay, e)
	}
	q.Value = encode(map[string]any{"archived": false, "expectedRevision": archived.Revision})
	if _, err = s.ThreadOperation(t.Context(), q); !errors.Is(err, ErrConflict) {
		t.Fatalf("same key changed=%v", err)
	}
	q.IdempotencyKey = "restore"
	result, err = s.ThreadOperation(t.Context(), q)
	if err != nil || result.(api.Thread).Archived {
		t.Fatalf("restore=%+v %v", result, err)
	}
}
