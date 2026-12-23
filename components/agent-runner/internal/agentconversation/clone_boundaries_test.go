package agentconversation

import (
	"encoding/json"
	"errors"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectCloneDefaultAndInvalidAdmissionLimit(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectFixture(t, s, "clone-default-limit")
	for _, id := range []string{"first", "second", "over-limit"} {
		q := projectCloneRequest(p.ID, id)
		q.Limit = 0
		_, err := s.Clone(t.Context(), q)
		if id == "over-limit" {
			if !errors.Is(err, ErrActive) {
				t.Fatalf("default user active bound changed: %v", err)
			}
		} else if err != nil {
			t.Fatal(err)
		}
	}
	q := projectCloneRequest(p.ID, "invalid-limit")
	q.Limit = 1
	if _, err := s.Clone(t.Context(), q); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid limit accepted: %v", err)
	}
	for _, q := range []api.Request{
		{Operation: "clone.reconcile", WorkspaceID: "workspace", ConversationID: "forbidden-scope"},
		{Operation: "clone.unknown", WorkspaceID: "workspace", ProjectID: p.ID},
		{Operation: "clone.complete", WorkspaceID: "workspace", ProjectID: p.ID, TurnID: "missing-job", Status: "succeeded"},
	} {
		if _, err := s.Clone(t.Context(), q); err == nil {
			t.Fatalf("invalid operation or cross-job completion accepted: %+v", q)
		}
	}
}

func TestProjectCloneClaimRechecksQueuedOwner(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectFixture(t, s, "queued-owner")
	for _, id := range []string{"first", "second", "foreign-queued"} {
		if _, err := s.Clone(t.Context(), projectCloneRequest(p.ID, id)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`UPDATE project_repository_clones SET document=json_set(document,'$.UserID','other-owner') WHERE id='foreign-queued'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Clone(t.Context(), api.Request{Operation: "clone.complete", WorkspaceID: "workspace", ProjectID: p.ID, TurnID: "first", Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Clone(t.Context(), api.Request{Operation: "clone.reconcile", WorkspaceID: "workspace"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("queued owner was trusted without authorization: %v", err)
	}
}

func TestLegacyCloneImportIntoArchivedProjectIsInterrupted(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := archivePurgeFixture(t, s, createProjectFixture(t, s, "legacy-archived-import"))
	legacyCloneCall(t, s, "clone.legacy.import", legacyCloneRecord(p.ID, "archived-source", "queued"))
	if cloneState(t, s, "archived-source") != "interrupted" {
		t.Fatal("archived legacy queue did not converge without execution")
	}
}

func TestLegacyCloneImportCannotResurrectPurgedProject(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := archivePurgeFixture(t, s, createProjectFixture(t, s, "purged-legacy"))
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return nil }})
	if _, err := s.ProjectOperation(t.Context(), purgeRequest(p)); err != nil {
		t.Fatal(err)
	}
	legacyCloneCall(t, s, "clone.legacy.import", legacyCloneRecord(p.ID, "late-legacy", "queued"))
	var count int
	if err := s.db.QueryRow(`SELECT count(*) FROM legacy_project_repository_clones`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("legacy handoff resurrected purged data: %d %v", count, err)
	}
}

func TestLegacyCloneImportRejectsUnsafeTerminalCodeAndForeignProject(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectFixture(t, s, "legacy-unsafe-source")
	for _, state := range []string{"unknown", "failed"} {
		record := legacyCloneRecord(p.ID, state, state)
		record["errorCode"] = "raw stderr contains secret"
		q := api.Request{Operation: "clone.legacy.import", Value: encode([]any{record})}
		if _, err := s.Clone(t.Context(), q); !errors.Is(err, ErrInvalid) {
			t.Fatalf("unsafe terminal source accepted: %v", err)
		}
	}
	p.UserID = "other-owner"
	if _, err := s.db.Exec(`UPDATE projects SET document=? WHERE id=?`, encode(p), p.ID); err != nil {
		t.Fatal(err)
	}
	q := api.Request{Operation: "clone.legacy.import", Value: encode([]any{legacyCloneRecord(p.ID, "foreign-project", "queued")})}
	if _, err := s.Clone(t.Context(), q); !errors.Is(err, ErrForbidden) {
		t.Fatalf("foreign project ownership was ignored: %v", err)
	}
	q.Operation, q.Value = "clone.legacy.unknown", json.RawMessage(`[]`)
	if _, err := s.Clone(t.Context(), q); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown migration command accepted: %v", err)
	}
}
