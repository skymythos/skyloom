package agentconversation

import (
	"context"
	"errors"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type forcePurgeValidationWorkspace struct {
	purgeTestWorkspace
	force func(context.Context) (func(), error)
}

func (w *forcePurgeValidationWorkspace) ForceReservePurge(ctx context.Context, _, _ string) (func(), error) {
	return w.force(ctx)
}

// 错误确认不能先取消运行任务，prepare 也必须保持只读；真正删除才取得强制预约。
func TestProjectPurgeValidatesIdentityBeforeAnyForcedCancellation(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectFixture(t, s, "force-identity")
	forced, normal := 0, 0
	w := &forcePurgeValidationWorkspace{
		purgeTestWorkspace: purgeTestWorkspace{
			reserve: func(context.Context) (func(), error) { normal++; return func() {}, nil },
			remove:  func(ProjectPurgePlan) error { return errors.New("retain intent") },
		},
		force: func(context.Context) (func(), error) { forced++; return func() {}, nil },
	}
	s.SetProjectPurgeWorkspace(w)
	raw, err := s.ProjectOperation(t.Context(), purgeRequest(p))
	assertPurgeNotStarted(t, raw, err, "conflict")
	p = archivePurgeFixture(t, s, p)
	q := purgeRequest(p)
	q.Value = encode(api.ProjectPurgeRequest{ConfirmName: "wrong"})
	raw, err = s.ProjectOperation(t.Context(), q)
	assertPurgeNotStarted(t, raw, err, "conflict")
	q = purgeRequest(p)
	q.ExpectedRevision++
	raw, err = s.ProjectOperation(t.Context(), q)
	assertPurgeNotStarted(t, raw, err, "conflict")
	if forced != 0 || normal != 0 {
		t.Fatalf("invalid identity canceled work: force=%d normal=%d", forced, normal)
	}
	q = purgeRequest(p)
	q.Operation = "project.purge.prepare"
	if _, err = s.ProjectOperation(t.Context(), q); err != nil || forced != 0 || normal != 1 {
		t.Fatalf("read-only prepare forced work: force=%d normal=%d err=%v", forced, normal, err)
	}
	q.Operation = "project.purge"
	if _, err = s.ProjectOperation(t.Context(), q); err == nil || forced != 1 {
		t.Fatalf("valid deletion skipped forced cancellation: force=%d err=%v", forced, err)
	}
	q.IdempotencyKey = "different-command"
	if _, err = s.ProjectOperation(t.Context(), q); !errors.Is(err, ErrConflict) || forced != 1 {
		t.Fatalf("different command canceled work: force=%d err=%v", forced, err)
	}
}

func TestProjectPurgeFencesDispatchAndSourceWrites(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := archivePurgeFixture(t, s, createProjectFixture(t, s, "dispatch-fenced"))
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return errors.New("retain intent") }})
	if _, err := s.ProjectOperation(t.Context(), purgeRequest(p)); err == nil {
		t.Fatal("removal failure was hidden")
	}
	for _, statement := range []string{
		`INSERT INTO project_dispatch_authorities(workspace,project,parent,document) VALUES('workspace',?,'parent','{}')`,
		`INSERT INTO project_dispatch_records(id,workspace,project,parent,work,operation_revision,document) VALUES('late','workspace',?,'parent','work',1,'{}')`,
		`INSERT INTO project_source_events(project,sequence,document) VALUES(?,1,'{}')`,
		`INSERT INTO project_source_state(project,last_sequence) VALUES(?,1)`,
	} {
		if _, err := s.db.Exec(statement, p.ID); err == nil {
			t.Fatalf("late asynchronous write revived purging project: %s", statement)
		}
	}
	other := createProjectFixture(t, s, "other-unblocked")
	if _, err := s.db.Exec(`INSERT INTO project_source_state(project,last_sequence) VALUES(?,1)`, other.ID); err != nil {
		t.Fatalf("unrelated project was fenced: %v", err)
	}
}

func TestProjectPurgeChecksSafetyBeforeCancelingFileRequests(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := archivePurgeFixture(t, s, createProjectFixture(t, s, "unsafe-directory"))
	forced := false
	s.SetProjectPurgeWorkspace(&forcePurgeValidationWorkspace{
		purgeTestWorkspace: purgeTestWorkspace{
			prepare: func(ProjectPurgePlan) error { return ErrInvalid },
			remove:  func(ProjectPurgePlan) error { t.Fatal("unsafe cleanup reached"); return nil },
		},
		force: func(context.Context) (func(), error) { forced = true; return func() {}, nil },
	})
	raw, err := s.ProjectOperation(t.Context(), purgeRequest(p))
	assertPurgeNotStarted(t, raw, err, "invalid")
	if forced {
		t.Fatal("unsafe request stopped project work before admission")
	}
}
