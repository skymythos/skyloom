package agentconversation

import (
	"errors"
	"path/filepath"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestLocalDirectoriesPersistAcrossPrepareAcceptAndProjects(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	dirs := []api.LocalDirectoryBinding{
		{ID: "dir-1", Path: "/Users/alice/Github/app", Label: "app", Branch: "main"},
	}

	single := sessionCreationConversation("single-local", "")
	single.LocalDirectories = dirs
	prepared, err := s.Prepare(t.Context(), single)
	if err != nil || len(prepared.LocalDirectories) != 1 || prepared.LocalDirectories[0] != dirs[0] {
		t.Fatalf("Prepare localDirectories = %+v, err=%v", prepared.LocalDirectories, err)
	}
	replayed, err := s.Prepare(t.Context(), single)
	if err != nil || len(replayed.LocalDirectories) != 1 {
		t.Fatalf("Prepare replay = %+v, err=%v", replayed.LocalDirectories, err)
	}
	singleChanged := single
	singleChanged.LocalDirectories = []api.LocalDirectoryBinding{{ID: "dir-2", Path: "/Users/alice/Github/other", Label: "other"}}
	if _, err := s.Prepare(t.Context(), singleChanged); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on localDirectories replay mismatch, got %v", err)
	}

	accepted, _, err := s.Accept(t.Context(), acceptRequestForLocalDirs("accept-local", dirs), "accept-local")
	if err != nil || len(accepted.Conversation.LocalDirectories) != 1 || accepted.Conversation.LocalDirectories[0] != dirs[0] {
		t.Fatalf("Accept localDirectories = %+v, err=%v", accepted.Conversation.LocalDirectories, err)
	}

	p := api.Project{
		ID:               "proj-local",
		WorkspaceID:      "workspace",
		UserID:           "owner",
		Name:             "Local Project",
		RootPath:         filepath.Join(t.TempDir(), "managed"),
		LocalDirectories: dirs,
	}
	createdRaw, err := s.ProjectOperation(t.Context(), api.Request{
		Operation: "project.create", WorkspaceID: p.WorkspaceID, ProjectID: p.ID, IdempotencyKey: "create-proj-local", Value: encode(p),
	})
	if err != nil {
		t.Fatalf("project.create err=%v", err)
	}
	created := createdRaw.(api.Project)
	if len(created.LocalDirectories) != 1 || created.LocalDirectories[0] != dirs[0] {
		t.Fatalf("created.LocalDirectories = %+v", created.LocalDirectories)
	}

	// Omitting localDirectories in project.update preserves existing bindings.
	omitUpdate := map[string]any{
		"id": created.ID, "workspaceId": created.WorkspaceID, "userId": created.UserID,
		"name": "Local Project Renamed", "instructions": "keep", "archived": false,
	}
	updatedRaw, err := s.ProjectOperation(t.Context(), api.Request{
		Operation: "project.update", WorkspaceID: created.WorkspaceID, ProjectID: created.ID,
		ExpectedRevision: created.Revision, IdempotencyKey: "upd-omit", Value: encode(omitUpdate),
	})
	if err != nil {
		t.Fatalf("project.update omit err=%v", err)
	}
	updated := updatedRaw.(api.Project)
	if len(updated.LocalDirectories) != 1 || updated.LocalDirectories[0] != dirs[0] {
		t.Fatalf("project.update omit did not preserve localDirectories: %+v", updated.LocalDirectories)
	}

	// Explicit empty array clears localDirectories.
	clearUpdate := map[string]any{
		"id": updated.ID, "workspaceId": updated.WorkspaceID, "userId": updated.UserID,
		"name": updated.Name, "instructions": "clear", "archived": false,
		"localDirectories": []api.LocalDirectoryBinding{},
	}
	clearedRaw, err := s.ProjectOperation(t.Context(), api.Request{
		Operation: "project.update", WorkspaceID: updated.WorkspaceID, ProjectID: updated.ID,
		ExpectedRevision: updated.Revision, IdempotencyKey: "upd-clear", Value: encode(clearUpdate),
	})
	if err != nil {
		t.Fatalf("project.update clear err=%v", err)
	}
	cleared := clearedRaw.(api.Project)
	if len(cleared.LocalDirectories) != 0 {
		t.Fatalf("project.update clear did not clear localDirectories: %+v", cleared.LocalDirectories)
	}
}

func TestLocalDirectoriesRejectInvalidInputs(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	bad := []api.LocalDirectoryBinding{{Path: "relative/dir"}}
	single := sessionCreationConversation("bad-single", "")
	single.LocalDirectories = bad
	if _, err := s.Prepare(t.Context(), single); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Prepare accepted invalid local directory: %v", err)
	}
	proj := createProjectFixture(t, s, "proj-reject")
	withProj := sessionCreationConversation("proj-conv", proj.ID)
	withProj.LocalDirectories = []api.LocalDirectoryBinding{{Path: "/Users/alice/app"}}
	if _, err := s.Prepare(t.Context(), withProj); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Prepare accepted conversation localDirectories with projectId: %v", err)
	}
	badProj := api.Project{
		ID: "bad-proj", WorkspaceID: "workspace", UserID: "owner", Name: "Bad",
		RootPath: filepath.Join(t.TempDir(), "managed"), LocalDirectories: bad,
	}
	if _, err := s.ProjectOperation(t.Context(), api.Request{
		Operation: "project.create", WorkspaceID: badProj.WorkspaceID, ProjectID: badProj.ID, IdempotencyKey: "bad-proj", Value: encode(badProj),
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("project.create accepted invalid local directory: %v", err)
	}
}

func acceptRequestForLocalDirs(id string, dirs []api.LocalDirectoryBinding) api.Accept {
	out := fixture(id)
	out.Conversation.LocalDirectories = dirs
	return out
}
