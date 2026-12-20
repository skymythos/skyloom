package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"os"
	"path/filepath"
	"testing"
)

func TestProjectPurgeCleanupFailureStagesResumeOriginalCommand(t *testing.T) {
	t.Parallel()
	for _, phase := range []string{"records", "complete", "journal"} {
		t.Run(phase, func(t *testing.T) {
			s := openTest(t)
			p := createProjectFixture(t, s, "stage-project")
			a := projectConversationFixture(t, s, p.ID, "stage-conversation")
			if _, err := s.db.Exec(`UPDATE turns SET status='completed' WHERE id=?`, a.Turn.ID); err != nil {
				t.Fatal(err)
			}
			p = archivePurgeFixture(t, s, p)
			s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return nil }})
			switch phase {
			case "records":
				if _, err := s.db.Exec(`CREATE TRIGGER purge_fault BEFORE DELETE ON messages BEGIN SELECT RAISE(ABORT,'injected records failure'); END`); err != nil {
					t.Fatal(err)
				}
			case "complete":
				if _, err := s.db.Exec(`CREATE TRIGGER purge_fault BEFORE DELETE ON projects BEGIN SELECT RAISE(ABORT,'injected completion failure'); END`); err != nil {
					t.Fatal(err)
				}
			case "journal":
				if err := os.Mkdir(filepath.Join(s.root, "events.ndjson"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			q := purgeRequest(p)
			if _, err := s.ProjectOperation(t.Context(), q); err == nil {
				t.Fatal("cleanup failure reported success")
			}
			raw, err := s.ProjectOperation(t.Context(), api.Request{Operation: "project.get", WorkspaceID: p.WorkspaceID, ProjectID: p.ID})
			if phase == "journal" {
				// 项目行已在压缩前事务中删除；压缩失败时投影不再可见，但持久意图仍可续作。
				if !errors.Is(err, ErrNotFound) {
					t.Fatalf("retry projection %#v %v", raw, err)
				}
			} else if err != nil || raw.(api.Project).PurgeState != "failed" {
				t.Fatalf("retry projection %#v %v", raw, err)
			}
			if phase == "journal" {
				if err = os.Remove(filepath.Join(s.root, "events.ndjson")); err != nil {
					t.Fatal(err)
				}
			} else {
				if _, err = s.db.Exec(`DROP TRIGGER purge_fault`); err != nil {
					t.Fatal(err)
				}
			}
			raw, err = s.ProjectOperation(t.Context(), q)
			if err != nil || !raw.(api.ProjectPurgeResult).Purged {
				t.Fatalf("resume %#v %v", raw, err)
			}
		})
	}
}
func TestProjectPurgeClearsLegacyMemoryAndRejectsUnavailableCapability(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := archivePurgeFixture(t, s, createProjectFixture(t, s, "legacy-project"))
	backend := s.projectMemoryBackend()
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return nil }})
	s.SetProjectMemoryBackend(struct{ projectmemory.Backend }{backend})
	raw, err := s.ProjectOperation(t.Context(), purgeRequest(p))
	assertPurgeNotStarted(t, raw, err, "unavailable")
	s.SetProjectMemoryBackend(backend)
	if _, err = s.db.Exec(`CREATE TABLE project_memories(id TEXT PRIMARY KEY,project TEXT,document BLOB)`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`INSERT INTO project_memories VALUES('memory',?,'private legacy')`, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ProjectOperation(t.Context(), purgeRequest(p)); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = s.db.QueryRow(`SELECT count(*) FROM project_memories`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("legacy retained %d %v", count, err)
	}
}

type retryPurgeMemory struct {
	projectmemory.Backend
	fail bool
}

func (b *retryPurgeMemory) PurgeProjectMemories(ctx context.Context, scope projectmemory.Scope, key string) error {
	if b.fail {
		return projectmemory.ErrUnavailable
	}
	return b.Backend.(projectmemory.Purger).PurgeProjectMemories(ctx, scope, key)
}
func TestProjectPurgeMemoryFailureAndMissingCapabilityAfterIntentRemainRetryable(t *testing.T) {
	t.Parallel()
	for _, missing := range []bool{false, true} {
		t.Run(fmt.Sprint(missing), func(t *testing.T) {
			s := openTest(t)
			p := archivePurgeFixture(t, s, createProjectFixture(t, s, "memory-stage"))
			backend := s.projectMemoryBackend()
			failing := &retryPurgeMemory{Backend: backend, fail: true}
			s.SetProjectMemoryBackend(failing)
			s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error {
				if missing {
					s.SetProjectMemoryBackend(struct{ projectmemory.Backend }{backend})
				}
				return nil
			}})
			q := purgeRequest(p)
			if _, err := s.ProjectOperation(t.Context(), q); err == nil {
				t.Fatal("memory failure ignored")
			}
			s.SetProjectMemoryBackend(backend)
			s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return nil }})
			raw, err := s.ProjectOperation(t.Context(), q)
			if err != nil || !raw.(api.ProjectPurgeResult).Purged {
				t.Fatalf("memory retry %#v %v", raw, err)
			}
		})
	}
}
func TestProjectPurgeRejectsCorruptReceiptAndCommandIdentityReuse(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := archivePurgeFixture(t, s, createProjectFixture(t, s, "receipt-project"))
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return errors.New("hold intent") }})
	q := purgeRequest(p)
	q.IdempotencyKey = "create-" + p.ID
	raw, err := s.ProjectOperation(t.Context(), q)
	assertPurgeNotStarted(t, raw, err, "conflict")
	q = purgeRequest(p)
	if _, err = s.ProjectOperation(t.Context(), q); err == nil {
		t.Fatal("hold failed")
	}
	if _, err = s.db.Exec(`UPDATE project_purges SET document='not json' WHERE project=?`, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ProjectOperation(t.Context(), q); !errors.Is(err, ErrInvalid) {
		t.Fatalf("corrupt receipt %v", err)
	}
}

func TestProjectPurgeDatabaseLossNeverAcknowledgesCleanup(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := archivePurgeFixture(t, s, createProjectFixture(t, s, "lost-storage"))
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return nil }})
	q := purgeRequest(p)
	input, fingerprint, err := parseProjectPurge(q)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func() error{
		"command identity":      func() error { return purgeCommandUnused(t.Context(), tx, q) },
		"conversation scope":    func() error { _, e := purgeConversationIDs(t.Context(), tx, q); return e },
		"thread scope":          func() error { _, e := purgeThreads(t.Context(), tx, q); return e },
		"shared root":           func() error { return s.purgeExclusiveRoot(t.Context(), tx, p) },
		"root reservation":      func() error { return s.purgeRootAvailable(t.Context(), tx, p.RootPath) },
		"recreation fence":      func() error { return s.purgeRecreationAllowed(t.Context(), tx, p.ID) },
		"conversation records":  func() error { return erasePurgeConversation(t.Context(), tx, "conversation") },
		"conversation identity": func() error { return erasePurgeConversationRows(t.Context(), tx, []string{"conversation"}) },
		"legacy memory":         func() error { return eraseLegacyProjectMemories(t.Context(), tx, p.ID) },
	}
	for name, check := range cases {
		t.Run(name, func(t *testing.T) {
			if e := check(); !errors.Is(e, sql.ErrTxDone) {
				t.Fatalf("lost transaction error %v", e)
			}
		})
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	checks := []func() error{func() error { _, _, e := s.loadPurgeIntent(t.Context(), q, input, fingerprint); return e }, func() error { _, e := s.prepareProjectPurge(t.Context(), q); return e }, func() error { return s.purgeStillExclusive(t.Context(), p) }, func() error { return s.eraseProjectRecords(t.Context(), ProjectPurgePlan{Project: p}) }, func() error { return s.completeProjectPurge(t.Context(), ProjectPurgePlan{Project: p}) }, func() error { return s.initPurgeGuards(t.Context()) }}
	for _, check := range checks {
		if e := check(); e == nil {
			t.Fatal("lost database was accepted")
		}
	}
	raw, err := s.ProjectOperation(t.Context(), q)
	if err == nil || raw.(api.ProjectPurgeResult).Purged || raw.(api.ProjectPurgeResult).NotStarted {
		t.Fatalf("unknown storage outcome acknowledged %#v %v", raw, err)
	}
}
func TestProjectPurgeRejectsMissingConfirmationAndCorruptOtherProject(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := archivePurgeFixture(t, s, createProjectFixture(t, s, "corrupt-neighbor"))
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { t.Fatal("invalid proof removed files"); return nil }})
	q := purgeRequest(p)
	for _, value := range []json.RawMessage{nil, json.RawMessage(`{"confirmName":42}`), json.RawMessage(`{}`)} {
		q.Value = value
		if _, err := s.ProjectOperation(t.Context(), q); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid confirmation %s %v", value, err)
		}
	}
	other := createProjectFixture(t, s, "broken-neighbor")
	if _, err := s.db.Exec(`UPDATE projects SET document='42' WHERE id=?`, other.ID); err != nil {
		t.Fatal(err)
	}
	raw, err := s.ProjectOperation(t.Context(), purgeRequest(p))
	assertPurgeNotStarted(t, raw, err, "invalid")
}
