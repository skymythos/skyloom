package agentconversation

import (
	"context"

	"errors"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"os"
	"path/filepath"
	"testing"
)

type purgeTestWorkspace struct {
	reserve func(context.Context) (func(), error)
	prepare func(ProjectPurgePlan) error
	remove  func(ProjectPurgePlan) error
}

func (p *purgeTestWorkspace) ReservePurge(ctx context.Context, _, _ string) (func(), error) {
	if p.reserve != nil {
		return p.reserve(ctx)
	}
	return func() {}, ctx.Err()
}

func (p *purgeTestWorkspace) Prepare(_ context.Context, plan ProjectPurgePlan) error {
	if p.prepare != nil {
		return p.prepare(plan)
	}
	return nil
}
func (p *purgeTestWorkspace) Remove(_ context.Context, plan ProjectPurgePlan) error {
	return p.remove(plan)
}
func archivePurgeFixture(t *testing.T, s *Store, p api.Project) api.Project {
	t.Helper()
	current, e := s.project(t.Context(), s.db, p.WorkspaceID, p.ID, true)
	if e != nil {
		t.Fatal(e)
	}
	p = current
	raw, err := s.ProjectOperation(t.Context(), api.Request{Operation: "project.delete", WorkspaceID: p.WorkspaceID, ProjectID: p.ID, ExpectedRevision: p.Revision, IdempotencyKey: "archive-" + p.ID})
	if err != nil {
		t.Fatal(err)
	}
	return raw.(api.Project)
}
func purgeRequest(p api.Project) api.Request {
	return api.Request{Operation: "project.purge", WorkspaceID: p.WorkspaceID, ProjectID: p.ID, ExpectedRevision: p.Revision, IdempotencyKey: "purge-" + p.ID, Value: encode(api.ProjectPurgeRequest{ConfirmName: p.Name})}
}
func TestProjectPurgePhysicallyDeletesRecordsMemoryAndJournal(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectFixture(t, s, "purge-project")
	accepted := projectConversationFixture(t, s, p.ID, "purge-conversation")
	if _, err := s.db.Exec(`UPDATE turns SET status='completed' WHERE id=?`, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(p.RootPath, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(p.RootPath, "private.txt")
	if err := os.WriteFile(file, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(plan ProjectPurgePlan) error { return os.RemoveAll(plan.Project.RootPath) }})
	p = archivePurgeFixture(t, s, p)
	if err := s.ExportJournal(t.Context()); err != nil {
		t.Fatal(err)
	}
	q := purgeRequest(p)
	raw, err := s.ProjectOperation(t.Context(), q)
	if err != nil || !raw.(api.ProjectPurgeResult).Purged {
		t.Fatalf("purge %#v %v", raw, err)
	}
	if _, err = os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("file retained %v", err)
	}
	for _, table := range []string{"projects", "conversations", "messages", "turns", "events", "requests", "learning_outbox", "observability_outbox"} {
		var n int
		if err = s.db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s count=%d err=%v", table, n, err)
		}
	}
	if _, err = s.projectMemoryBackend().ListProjectMemories(t.Context(), projectMemoryScope(s.owner, p.WorkspaceID, p.ID), true); !errors.Is(err, projectmemory.ErrNotFound) {
		t.Fatalf("memory %v", err)
	}
	raw, err = s.ProjectOperation(t.Context(), q)
	if err != nil || !raw.(api.ProjectPurgeResult).Purged {
		t.Fatalf("replay %v", err)
	}
	q.IdempotencyKey = "different"
	if _, err = s.ProjectOperation(t.Context(), q); !errors.Is(err, ErrConflict) {
		t.Fatalf("key conflict %v", err)
	}
}
func TestProjectPurgeFailureRestartAndWriteFence(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectFixture(t, s, "recover-project")
	a := projectConversationFixture(t, s, p.ID, "recover-conversation")
	if _, err := s.db.Exec(`UPDATE turns SET status='completed' WHERE id=?`, a.Turn.ID); err != nil {
		t.Fatal(err)
	}
	p = archivePurgeFixture(t, s, p)
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return errors.New("injected removal failure") }})
	q := purgeRequest(p)
	if _, err := s.ProjectOperation(t.Context(), q); err == nil {
		t.Fatal("expected injected failure")
	}
	raw, err := s.ProjectOperation(t.Context(), api.Request{Operation: "project.get", WorkspaceID: p.WorkspaceID, ProjectID: p.ID})
	if err != nil || raw.(api.Project).PurgeState != "failed" || raw.(api.Project).Revision != p.Revision {
		t.Fatalf("failure projection %#v %v", raw, err)
	}
	if _, err = s.ProjectContext(t.Context(), p.WorkspaceID, p.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("context should fence: %v", err)
	}
	if _, err = s.db.Exec(`UPDATE turns SET status='running' WHERE id=?`, a.Turn.ID); err == nil {
		t.Fatal("async write bypassed durable fence")
	}
	backend := s.projectMemoryBackend()
	root := s.root
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(root, s.owner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	reopened.SetProjectMemoryBackend(backend)
	reopened.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return nil }})
	if raw, err = reopened.ProjectOperation(t.Context(), q); err != nil || !raw.(api.ProjectPurgeResult).Purged {
		t.Fatalf("restart replay %#v %v", raw, err)
	}
}
func TestProjectPurgeRequiresArchiveNameAndRevision(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectFixture(t, s, "protected")
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { t.Fatal("must not remove"); return nil }})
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
}
func assertPurgeNotStarted(t *testing.T, raw any, err error, reason string) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	result, ok := raw.(api.ProjectPurgeResult)
	if !ok || !result.NotStarted || result.Purged || result.Reason != reason {
		t.Fatalf("not started %#v", raw)
	}
}

func TestProjectPurgeRemovesActiveTurnCloneQuestionAndThread(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"turn", "clone", "question", "interrupted question", "thread"} {
		t.Run(kind, func(t *testing.T) {
			s := openTest(t)
			p := createProjectFixture(t, s, "busy-project")
			a := projectConversationFixture(t, s, p.ID, "busy-conversation")
			if _, err := s.db.Exec(`UPDATE turns SET status='completed' WHERE id=?`, a.Turn.ID); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "turn":
				if _, err := s.db.Exec(`UPDATE turns SET status='running' WHERE id=?`, a.Turn.ID); err != nil {
					t.Fatal(err)
				}
			case "clone":
				if _, err := s.db.Exec(`INSERT INTO collaboration(id,conversation,kind,revision,document) VALUES('clone',?,'clone',1,'{"state":"running"}')`, a.Conversation.ID); err != nil {
					t.Fatal(err)
				}
			case "question", "interrupted question":
				waitState := "waiting"
				if kind == "interrupted question" {
					waitState = "interrupted"
				}
				if _, err := s.db.Exec(`INSERT INTO user_questions(id,conversation,turn,workspace,state,wait_state,expires_at,created_at,document) VALUES('question',?,?,'workspace','pending',?,0,1,'{}')`, a.Conversation.ID, a.Turn.ID, waitState); err != nil {
					t.Fatal(err)
				}
			case "thread":
				if _, err := s.db.Exec(`INSERT INTO project_threads(id,workspace,project,parent,state,revision,document) VALUES(?,'workspace',?,?,'preparing',1,'{}')`, a.Conversation.ID, p.ID, a.Conversation.ID); err != nil {
					t.Fatal(err)
				}
			}
			p = archivePurgeFixture(t, s, p)
			s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return nil }})
			prepare := purgeRequest(p)
			prepare.Operation = "project.purge.prepare"
			if _, err := s.ProjectOperation(t.Context(), prepare); err != nil {
				t.Fatal(err)
			}
			raw, err := s.ProjectOperation(t.Context(), purgeRequest(p))
			if err != nil || !raw.(api.ProjectPurgeResult).Purged {
				t.Fatalf("active record blocked permanent deletion: %#v %v", raw, err)
			}
			for _, table := range []string{"projects", "turns", "user_questions", "project_threads", "collaboration"} {
				var count int
				if err = s.db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&count); err != nil || count != 0 {
					t.Fatalf("%s retained %d: %v", table, count, err)
				}
			}
		})
	}
}

func TestProjectPurgeInvalidKeysHaveNoSideEffects(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := archivePurgeFixture(t, s, createProjectFixture(t, s, "invalid-key"))
	called := false
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { called = true; return nil }})
	for _, key := range []string{"purge/1", `purge\1`, ".", "..", "line\nbreak", "nul\x00key"} {
		q := purgeRequest(p)
		q.IdempotencyKey = key
		if _, err := s.ProjectOperation(t.Context(), q); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%q: %v", key, err)
		}
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM project_purges`).Scan(&count); err != nil || count != 0 || called {
		t.Fatalf("invalid key side effects %d %v %v", count, called, err)
	}
}
func TestProjectPurgePreflightAndFailedRootRebinding(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := archivePurgeFixture(t, s, createProjectFixture(t, s, "reserved-root"))
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return errors.New("injected failure") }})
	q := purgeRequest(p)
	prepare := q
	prepare.Operation = "project.purge.prepare"
	if _, err := s.ProjectOperation(t.Context(), prepare); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM project_purges`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("preflight persisted %d %v", count, err)
	}
	if _, err := s.ProjectOperation(t.Context(), q); err == nil {
		t.Fatal("expected failure")
	}
	for _, root := range []string{p.RootPath, filepath.Join(p.RootPath, "nested"), filepath.Dir(p.RootPath)} {
		other := api.Project{ID: "new-project", UserID: s.owner, WorkspaceID: p.WorkspaceID, Name: "unrelated", RootPath: root}
		_, err := s.ProjectOperation(t.Context(), api.Request{Operation: "project.create", ProjectID: other.ID, WorkspaceID: other.WorkspaceID, IdempotencyKey: "new-project", Value: encode(other)})
		if !errors.Is(err, ErrConflict) {
			t.Fatalf("root %s: %v", root, err)
		}
	}
	if _, err := s.ProjectOperation(t.Context(), prepare); err != nil {
		t.Fatalf("same preflight should resume %v", err)
	}
}

func TestProjectPurgeVersionRaceReturnsAuthoritativeNotStarted(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := archivePurgeFixture(t, s, createProjectFixture(t, s, "version-race"))
	called := false
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { called = true; return nil }})
	q := purgeRequest(p)
	prepare := q
	prepare.Operation = "project.purge.prepare"
	if _, err := s.ProjectOperation(t.Context(), prepare); err != nil {
		t.Fatal(err)
	}
	p.Instructions = "changed concurrently"
	if _, err := s.ProjectOperation(t.Context(), api.Request{Operation: "project.update", WorkspaceID: p.WorkspaceID, ProjectID: p.ID, ExpectedRevision: p.Revision, IdempotencyKey: "change", Value: encode(p)}); err != nil {
		t.Fatal(err)
	}
	raw, err := s.ProjectOperation(t.Context(), q)
	assertPurgeNotStarted(t, raw, err, "conflict")
	var count int
	if err = s.db.QueryRow(`SELECT count(*) FROM project_purges`).Scan(&count); err != nil || count != 0 || called {
		t.Fatalf("side effect %d %v %v", count, called, err)
	}
	p.Revision++
	p.Archived = false
	if _, err = s.ProjectOperation(t.Context(), api.Request{Operation: "project.update", WorkspaceID: p.WorkspaceID, ProjectID: p.ID, ExpectedRevision: p.Revision, IdempotencyKey: "restore", Value: encode(p)}); err != nil {
		t.Fatalf("project trapped after known refusal %v", err)
	}
}

func TestProjectPurgeTombstoneRejectsRecreationBeforeDirectoryResolver(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := archivePurgeFixture(t, s, createProjectFixture(t, s, "no-recreate"))
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return nil }})
	if _, err := s.ProjectOperation(t.Context(), purgeRequest(p)); err != nil {
		t.Fatal(err)
	}
	called := false
	s.SetProjectRootResolver(func(context.Context, string, string, string) (string, error) { called = true; return p.RootPath, nil })
	replacement := api.Project{ID: p.ID, UserID: s.owner, WorkspaceID: p.WorkspaceID, Name: "replacement", RootPath: p.RootPath}
	_, err := s.ProjectOperation(t.Context(), api.Request{Operation: "project.create", WorkspaceID: p.WorkspaceID, ProjectID: p.ID, IdempotencyKey: "new-create", Value: encode(replacement)})
	if !errors.Is(err, ErrConflict) || called {
		t.Fatalf("recreation err=%v resolverCalled=%v", err, called)
	}
}
func TestCanceledProjectPurgeCannotCreateLateIntent(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := archivePurgeFixture(t, s, createProjectFixture(t, s, "canceled-intent"))
	called := false
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { called = true; return nil }})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := s.ProjectOperation(ctx, purgeRequest(p))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled %v", err)
	}
	var count int
	if err = s.db.QueryRow(`SELECT count(*) FROM project_purges`).Scan(&count); err != nil || count != 0 || called {
		t.Fatalf("late intent count=%d called=%v err=%v", count, called, err)
	}
}

func TestProjectPurgePreservesUnrelatedReceiptWhoseContentMatchesID(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectFixture(t, s, "target-project")
	other := api.Project{ID: "other-project", UserID: s.owner, WorkspaceID: p.WorkspaceID, Name: "other", Instructions: p.ID, RootPath: filepath.Join(t.TempDir(), "other")}
	if _, err := s.ProjectOperation(t.Context(), api.Request{Operation: "project.create", WorkspaceID: p.WorkspaceID, ProjectID: other.ID, IdempotencyKey: "keep-other-receipt", Value: encode(other)}); err != nil {
		t.Fatal(err)
	}
	p = archivePurgeFixture(t, s, p)
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return nil }})
	if _, err := s.ProjectOperation(t.Context(), purgeRequest(p)); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM project_commands WHERE key='keep-other-receipt'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("unrelated receipt removed %d %v", count, err)
	}
}

func TestProjectPurgePreflightFailuresDoNotFenceOrDelete(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		cause  error
		reason string
	}{{"conflict", ErrConflict, "conflict"}, {"active", ErrActive, "active"}, {"invalid", ErrInvalid, "invalid"}, {"unavailable", ErrUnavailable, "unavailable"}, {"filesystem", errors.New("preflight io failure"), "preflight_failed"}} {
		t.Run(tc.name, func(t *testing.T) {
			s := openTest(t)
			p := archivePurgeFixture(t, s, createProjectFixture(t, s, "preflight-refusal"))
			s.SetProjectPurgeWorkspace(&purgeTestWorkspace{prepare: func(ProjectPurgePlan) error { return tc.cause }, remove: func(ProjectPurgePlan) error { t.Fatal("refused preflight removed files"); return nil }})
			raw, err := s.ProjectOperation(t.Context(), purgeRequest(p))
			assertPurgeNotStarted(t, raw, err, tc.reason)
			var count int
			if err = s.db.QueryRow(`SELECT count(*) FROM project_purges`).Scan(&count); err != nil || count != 0 {
				t.Fatalf("refusal persisted %d %v", count, err)
			}
		})
	}
}
