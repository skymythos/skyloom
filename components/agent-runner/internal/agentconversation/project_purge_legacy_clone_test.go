package agentconversation

import (
	"errors"
	"testing"
)

func TestProjectPurgeIncludesLegacyCloneQueueAndPreservesUnrelatedHistory(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"queued", "running"} {
		t.Run(state, func(t *testing.T) {
			s := openTest(t)
			p := archivePurgeFixture(t, s, createProjectFixture(t, s, "legacy-cloning"))
			if _, err := s.db.Exec(`INSERT INTO legacy_project_repository_clones(id,project,workspace,revision,document) VALUES('legacy',?,?,1,?),('unrelated','old-missing-project',?,1,'{"state":"failed"}')`, p.ID, p.WorkspaceID, encode(map[string]any{"state": state}), p.WorkspaceID); err != nil {
				t.Fatal(err)
			}
			q := purgeRequest(p)
			s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return errors.New("retain legacy fence") }})
			if _, err := s.ProjectOperation(t.Context(), q); err == nil {
				t.Fatal("expected injected failure")
			}
			assertLegacyClonePurgeFence(t, s, p.WorkspaceID, p.ID)
			s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return nil }})
			if _, err := s.ProjectOperation(t.Context(), q); err != nil {
				t.Fatal(err)
			}
			assertLegacyClonePurgeFence(t, s, p.WorkspaceID, p.ID)
			var id string
			if err := s.db.QueryRow(`SELECT id FROM legacy_project_repository_clones`).Scan(&id); err != nil || id != "unrelated" {
				t.Fatalf("purge retained target clone or removed unrelated history: id=%s err=%v", id, err)
			}
		})
	}
}

func assertLegacyClonePurgeFence(t *testing.T, s *Store, workspace, project string) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO legacy_project_repository_clones(id,project,workspace,revision,document) VALUES('late',?,?,1,'{}')`, project, workspace); err == nil {
		t.Fatal("legacy import revived purging or completed project")
	}
	var exists bool
	if err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM legacy_project_repository_clones WHERE id='legacy')`).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if !exists {
		return
	}
	if _, err := s.db.Exec(`UPDATE legacy_project_repository_clones SET document='{"state":"running"}' WHERE id='legacy'`); err == nil {
		t.Fatal("legacy clone async update bypassed purge fence")
	}
}
