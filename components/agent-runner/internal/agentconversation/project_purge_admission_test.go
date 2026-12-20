package agentconversation

import (
	"context"
	"errors"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
)

type purgeAdmissionMemory struct {
	projectmemory.Backend
	purge func(context.Context, projectmemory.Scope, string) error
}

func (m purgeAdmissionMemory) PurgeProjectMemories(ctx context.Context, scope projectmemory.Scope, key string) error {
	return m.purge(ctx, scope, key)
}

func TestProjectPurgeReservesBeforeSQLiteAndReleasesBeforeMemoryRPC(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := archivePurgeFixture(t, s, createProjectFixture(t, s, "admitted"))
	reserved, releases := false, 0
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{
		reserve: func(ctx context.Context) (func(), error) {
			// 预约可能等待文件请求，而文件请求仍需读取同一 SQLite。
			bounded, cancel := context.WithTimeout(ctx, time.Second)
			defer cancel()
			if _, err := s.project(bounded, s.db, p.WorkspaceID, p.ID, true); err != nil {
				return nil, err
			}
			reserved = true
			return func() { reserved = false; releases++ }, nil
		},
		prepare: func(ProjectPurgePlan) error {
			if !reserved {
				return errors.New("directory identities captured before file admission drained")
			}
			return nil
		},
		remove: func(ProjectPurgePlan) error {
			if !reserved {
				return errors.New("file admission released before local removal")
			}
			return nil
		},
	})
	backend := s.projectMemoryBackend()
	s.SetProjectMemoryBackend(purgeAdmissionMemory{Backend: backend, purge: func(ctx context.Context, scope projectmemory.Scope, key string) error {
		if reserved {
			return errors.New("file admission held across memory RPC")
		}
		return backend.(projectmemory.Purger).PurgeProjectMemories(ctx, scope, key)
	}})
	if _, err := s.ProjectOperation(t.Context(), purgeRequest(p)); err != nil {
		t.Fatal(err)
	}
	if reserved || releases != 1 {
		t.Fatalf("reservation leaked or released twice: reserved=%v releases=%d", reserved, releases)
	}
}

func TestProjectPurgeReservationFailureCreatesNoIntent(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := archivePurgeFixture(t, s, createProjectFixture(t, s, "reservation-failed"))
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{reserve: func(context.Context) (func(), error) { return nil, context.Canceled }, remove: func(ProjectPurgePlan) error { t.Error("unreserved removal reached"); return nil }})
	for _, operation := range []string{"project.purge.prepare", "project.purge"} {
		q := purgeRequest(p)
		q.Operation = operation
		if _, err := s.ProjectOperation(t.Context(), q); !errors.Is(err, context.Canceled) {
			t.Fatalf("reservation error lost: %v", err)
		}
	}
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM project_purges`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("unreserved request persisted intent: count=%d err=%v", count, err)
	}
}

func TestProjectPurgeFencesAllThreadMutationTables(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p, parent, _ := threadFixture(t, s)
	th := bindThreadFixture(t, s, createThreadFixture(t, s, threadCreateRequest(p, parent, "purge-fence")), 1)
	p = archivePurgeFixture(t, s, p)
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return errors.New("retain intent") }})
	if _, err := s.ProjectOperation(t.Context(), purgeRequest(p)); err == nil {
		t.Fatal("expected injected failure")
	}
	q := api.Request{Operation: "project.thread.admission.close", WorkspaceID: th.WorkspaceID, ProjectID: th.ProjectID, ConversationID: th.ID, IdempotencyKey: "late-close", Value: encode(map[string]any{"workItemId": th.WorkItemID, "operationRevision": th.OperationRevision})}
	if _, err := s.ThreadOperation(t.Context(), q); !errors.Is(err, ErrConflict) {
		t.Fatalf("late closure admitted: %v", err)
	}
	// 异步写入口也须由持久触发器拒绝，不能仅依赖请求入口的检查。
	for _, table := range []string{"thread_admission_closures", "project_thread_deliveries", "project_thread_reviews"} {
		var err error
		if table == "thread_admission_closures" {
			_, err = s.db.Exec(`INSERT INTO thread_admission_closures(workspace,key,thread,document) VALUES(?,?,?,'{}')`, th.WorkspaceID, "late", th.ID)
		} else {
			_, err = s.db.Exec(`INSERT INTO `+table+`(id,thread,document) VALUES(?,?,'{}')`, "late", th.ID)
		}
		if err == nil {
			t.Fatalf("%s bypassed purge fence", table)
		}
	}
}

func TestProjectPurgeIncludesProjectCloneQueueAndRecords(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"queued", "running"} {
		t.Run(state, func(t *testing.T) {
			s := openTest(t)
			p := archivePurgeFixture(t, s, createProjectFixture(t, s, "cloning"))
			if _, err := s.db.Exec(`INSERT INTO project_repository_clones(id,project,revision,document) VALUES('clone',?,1,?)`, p.ID, encode(map[string]any{"state": state})); err != nil {
				t.Fatal(err)
			}
			s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return errors.New("retain clone fence") }})
			if _, err := s.ProjectOperation(t.Context(), purgeRequest(p)); err == nil {
				t.Fatal("expected injected removal failure")
			}
			for _, statement := range []string{
				`UPDATE project_repository_clones SET document='{"state":"running"}' WHERE project=?`,
				`INSERT INTO project_repository_clones(id,project,revision,document) VALUES('late',?,1,'{}')`,
			} {
				if _, err := s.db.Exec(statement, p.ID); err == nil {
					t.Fatal("project clone bypassed purge fence")
				}
			}
			s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return nil }})
			if _, err := s.ProjectOperation(t.Context(), purgeRequest(p)); err != nil {
				t.Fatal(err)
			}
			var count int
			if err := s.db.QueryRow(`SELECT count(*) FROM project_repository_clones`).Scan(&count); err != nil || count != 0 {
				t.Fatalf("clone records retained: count=%d err=%v", count, err)
			}
			if _, err := s.db.Exec(`INSERT INTO project_repository_clones(id,project,revision,document) VALUES('late',?,1,'{}')`, p.ID); err == nil {
				t.Fatal("late clone bypassed durable purge fence")
			}
		})
	}
}
