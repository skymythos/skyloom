package agentconversation

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func legacyCloneRecord(project, id, state string) map[string]any {
	var record map[string]any
	_ = json.Unmarshal(projectCloneRequest(project, id).Value, &record)
	record["state"] = state
	if state == "running" {
		record["LeaseUntil"] = time.Now().UTC().Add(time.Hour)
	}
	return record
}

func legacyCloneCall(t *testing.T, s *Store, operation string, records ...map[string]any) any {
	t.Helper()
	value, err := s.Clone(t.Context(), api.Request{Operation: operation, WorkspaceID: "workspace", Value: encode(records)})
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func cloneState(t *testing.T, s *Store, id string) string {
	t.Helper()
	var state string
	if err := s.db.QueryRow(`SELECT json_extract(document,'$.state') FROM repository_clone_queue WHERE id=?`, id).Scan(&state); err != nil {
		t.Fatal(err)
	}
	return state
}

func TestLegacyProjectCloneImportIsIdempotentAndSharesCapacity(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectFixture(t, s, "legacy-import")
	legacyCloneCall(t, s, "clone.legacy.begin")
	if _, err := s.Clone(t.Context(), projectCloneRequest(p.ID, "new-before-migration")); !errors.Is(err, ErrActive) {
		t.Fatalf("migration did not fence new execution: %v", err)
	}
	running := legacyCloneRecord(p.ID, "legacy-running", "running")
	queued := legacyCloneRecord(p.ID, "legacy-queued", "queued")
	legacyCloneCall(t, s, "clone.legacy.import", running, queued)
	legacyCloneCall(t, s, "clone.legacy.import", running, queued)
	legacyCloneCall(t, s, "clone.legacy.finish")
	v, err := s.Clone(t.Context(), projectCloneRequest(p.ID, "new-running"))
	if err != nil || !decodeCloneResponse(t, v).Fresh {
		t.Fatalf("second slot unavailable: %v, %v", v, err)
	}
	q := api.Request{Operation: "clone.reconcile", WorkspaceID: "workspace"}
	v, err = s.Clone(t.Context(), q)
	if err != nil || decodeCloneResponse(t, v).Fresh {
		t.Fatalf("old running did not occupy a slot: %v, %v", v, err)
	}
	_, err = s.Clone(t.Context(), api.Request{Operation: "clone.complete", WorkspaceID: "workspace", ProjectID: p.ID, TurnID: "new-running", Status: "succeeded"})
	if err != nil {
		t.Fatal(err)
	}
	v, err = s.Clone(t.Context(), q)
	if err != nil || decodeCloneResponse(t, v).Record.ID != "legacy-queued" || !decodeCloneResponse(t, v).Fresh {
		t.Fatalf("legacy queue not handed to local execution: %v, %v", v, err)
	}
	_, err = s.Clone(t.Context(), api.Request{Operation: "clone.complete", WorkspaceID: "workspace", ProjectID: p.ID, TurnID: "legacy-queued", Status: "succeeded"})
	if err != nil {
		t.Fatal(err)
	}
	legacyCloneCall(t, s, "clone.legacy.import", queued)
	if cloneState(t, s, "legacy-queued") != "succeeded" {
		t.Fatal("migration retry overwrote local execution")
	}
	v, err = s.Clone(t.Context(), projectCloneRequest(p.ID, "legacy-queued"))
	if err != nil || decodeCloneResponse(t, v).Fresh || decodeCloneResponse(t, v).Record.ID != "legacy-queued" {
		t.Fatalf("legacy request lost idempotency: %v, %v", v, err)
	}
}

func TestLegacyCloneMigrationFenceSurvivesRestart(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectFixture(t, s, "restart-migration")
	legacyCloneCall(t, s, "clone.legacy.status")
	legacyCloneCall(t, s, "clone.legacy.begin")
	record := legacyCloneRecord(p.ID, "legacy-before-crash", "queued")
	legacyCloneCall(t, s, "clone.legacy.import", record)
	root := s.root
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if _, err = s.Clone(t.Context(), projectCloneRequest(p.ID, "after-restart")); !errors.Is(err, ErrActive) {
		t.Fatalf("restart bypassed migration fence: %v", err)
	}
	legacyCloneCall(t, s, "clone.legacy.import", record)
	legacyCloneCall(t, s, "clone.legacy.finish")
	var status struct{ Ready bool }
	if err = json.Unmarshal(encode(legacyCloneCall(t, s, "clone.legacy.status")), &status); err != nil || !status.Ready {
		t.Fatalf("completed migration status lost: %+v %v", status, err)
	}
	v, err := s.Clone(t.Context(), api.Request{Operation: "clone.reconcile", WorkspaceID: "workspace"})
	if err != nil || !decodeCloneResponse(t, v).Fresh || decodeCloneResponse(t, v).Record.ID != "legacy-before-crash" {
		t.Fatalf("durable queued job not recovered: %v %v", v, err)
	}
}

func TestLegacyProjectCloneSourceCompletionReleasesOnlyItsReservation(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectFixture(t, s, "legacy-completion")
	running := legacyCloneRecord(p.ID, "old-running", "running")
	legacyCloneCall(t, s, "clone.legacy.import", running)
	if cloneState(t, s, "old-running") != "running" {
		t.Fatal("unknown legacy execution was replayed or prematurely interrupted")
	}
	var body []byte
	if err := s.db.QueryRow(`SELECT document FROM legacy_project_repository_clones WHERE id='old-running'`).Scan(&body); err != nil {
		t.Fatal(err)
	}
	var saved struct{ LeaseUntil time.Time }
	if err := json.Unmarshal(body, &saved); err != nil || !saved.LeaseUntil.Equal(running["LeaseUntil"].(time.Time)) {
		t.Fatalf("legacy lease changed to the current job budget: %+v %v", saved, err)
	}
	if _, err := s.Clone(t.Context(), api.Request{Operation: "clone.complete", WorkspaceID: "workspace", ProjectID: p.ID, TurnID: "old-running", Status: "succeeded"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("local callback overwrote unknown legacy execution: %v", err)
	}
	running["state"] = "succeeded"
	legacyCloneCall(t, s, "clone.legacy.import", running)
	if cloneState(t, s, "old-running") != "succeeded" {
		t.Fatal("actual old execution result was lost")
	}
	expired := legacyCloneRecord(p.ID, "old-expired", "running")
	expired["LeaseUntil"] = time.Now().UTC().Add(-time.Hour)
	legacyCloneCall(t, s, "clone.legacy.import", expired)
	if cloneState(t, s, "old-expired") != "interrupted" {
		t.Fatal("expired execution remained active")
	}
	copied := legacyCloneRecord(p.ID, "lost-local-copy", "queued")
	copied["MigratedAt"] = time.Now().UTC()
	legacyCloneCall(t, s, "clone.legacy.import", copied)
	if cloneState(t, s, "lost-local-copy") != "interrupted" {
		t.Fatal("source queued falsely proved an already transferred job was never executed")
	}
}

func TestLegacyProjectCloneRejectsDigestAndOwnerMismatch(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectFixture(t, s, "legacy-conflict")
	record := legacyCloneRecord(p.ID, "same-request", "queued")
	legacyCloneCall(t, s, "clone.legacy.import", record)
	record["RequestSHA256"] = "different-digest"
	q := api.Request{Operation: "clone.legacy.import", Value: encode([]any{record})}
	if _, err := s.Clone(t.Context(), q); !errors.Is(err, ErrConflict) {
		t.Fatalf("migration changed request identity: %v", err)
	}
	record["UserID"] = "other-owner"
	q.Value = encode([]any{record})
	if _, err := s.Clone(t.Context(), q); !errors.Is(err, ErrInvalid) {
		t.Fatalf("foreign source accepted: %v", err)
	}
	missing := legacyCloneRecord("missing-project", "missing-source", "queued")
	legacyCloneCall(t, s, "clone.legacy.import", missing)
	if cloneState(t, s, "missing-source") != "failed" {
		t.Fatal("unbound legacy job remained executable")
	}
	q.Value = json.RawMessage(`{`)
	if _, err := s.Clone(t.Context(), q); !errors.Is(err, ErrInvalid) {
		t.Fatalf("malformed migration accepted: %v", err)
	}
}

func TestArchivedProjectCloneQueueConvergesAndPurgeProceeds(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectFixture(t, s, "archive-convergence")
	for _, id := range []string{"running-one", "running-two", "queued-archived"} {
		if _, err := s.Clone(t.Context(), projectCloneRequest(p.ID, id)); err != nil {
			t.Fatal(err)
		}
	}
	legacyCloneCall(t, s, "clone.legacy.import", legacyCloneRecord(p.ID, "legacy-archived", "queued"))
	keep := createProjectFixture(t, s, "keep-project")
	if _, err := s.Clone(t.Context(), projectCloneRequest(keep.ID, "keep-queued")); err != nil {
		t.Fatal(err)
	}
	p = archivePurgeFixture(t, s, p)
	v, err := s.Clone(t.Context(), api.Request{Operation: "clone.claim", WorkspaceID: "workspace", ProjectID: p.ID})
	if err != nil || decodeCloneResponse(t, v).Fresh {
		t.Fatalf("archived queue claimed: %v, %v", v, err)
	}
	for _, id := range []string{"queued-archived", "legacy-archived"} {
		if cloneState(t, s, id) != "interrupted" {
			t.Fatalf("archived queue leaked: %s", id)
		}
	}
	if cloneState(t, s, "running-one") != "running" {
		t.Fatal("archive changed a real running job without stopping Git")
	}
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return nil }})
	command := purgeRequest(p)
	raw, err := s.ProjectOperation(t.Context(), command)
	if err != nil || !raw.(api.ProjectPurgeResult).Purged {
		t.Fatalf("running clone records blocked force purge: value=%v err=%v", raw, err)
	}
	if raw, err = s.ProjectOperation(t.Context(), command); err != nil || !raw.(api.ProjectPurgeResult).Purged {
		t.Fatalf("completed purge replay failed: value=%v err=%v", raw, err)
	}
	var count int
	if err = s.db.QueryRow(`SELECT count(*) FROM repository_clone_queue WHERE project=?`, p.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("target clone records retained: count=%d err=%v", count, err)
	}
	if _, err = s.Clone(t.Context(), api.Request{Operation: "clone.complete", WorkspaceID: p.WorkspaceID, ProjectID: p.ID, TurnID: "running-one", Status: "succeeded"}); err == nil {
		t.Fatal("late target completion recreated purged clone")
	}
	if cloneState(t, s, "keep-queued") != "queued" {
		t.Fatal("purge changed unrelated queued clone")
	}
	v, err = s.Clone(t.Context(), api.Request{Operation: "clone.claim", WorkspaceID: keep.WorkspaceID, ProjectID: keep.ID})
	if err != nil || !decodeCloneResponse(t, v).Fresh || decodeCloneResponse(t, v).Record.ID != "keep-queued" {
		t.Fatalf("unrelated project did not continue after purge: value=%v err=%v", v, err)
	}
}
