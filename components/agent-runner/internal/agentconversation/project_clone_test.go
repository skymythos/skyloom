package agentconversation

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func projectCloneRequest(project, id string) api.Request {
	return api.Request{Operation: "clone.create", WorkspaceID: "workspace", ProjectID: project, Limit: 20, Value: encode(map[string]any{
		"id": id, "UserID": "owner", "WorkspaceID": "workspace", "ProjectID": project,
		"RequestID": id, "RequestSHA256": "digest-" + id, "DestinationKey": id,
		"path": "repositories/" + id, "URL": "https://git.example/repo.git", "BudgetTotal": "5m",
		"createdAt": time.Now().UTC(), "updatedAt": time.Now().UTC(),
	})}
}

func decodeCloneResponse(t *testing.T, value any) cloneQueueResponse {
	t.Helper()
	var out cloneQueueResponse
	if err := json.Unmarshal(encode(value), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestProjectCloneWithoutConversationSharesUserAdmission(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectFixture(t, s, "clone-project")
	if p.MainConversationID != "" {
		t.Fatal("fixture must not have a main conversation")
	}
	c := sessionCreationConversation("clone-conversation", "")
	if _, err := s.Prepare(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	v, err := s.Clone(t.Context(), projectCloneRequest(p.ID, "project-first"))
	if err != nil || !decodeCloneResponse(t, v).Fresh {
		t.Fatalf("project create: %v, %v", v, err)
	}
	q := projectCloneRequest("", "conversation-first")
	var fields map[string]any
	_ = json.Unmarshal(q.Value, &fields)
	fields["ConversationID"] = c.ID
	q.ConversationID, q.Value = c.ID, encode(fields)
	v, err = s.Clone(t.Context(), q)
	if err != nil || !decodeCloneResponse(t, v).Fresh {
		t.Fatalf("conversation create: %v, %v", v, err)
	}
	v, err = s.Clone(t.Context(), projectCloneRequest(p.ID, "project-next"))
	if err != nil || decodeCloneResponse(t, v).Fresh {
		t.Fatalf("project exceeded user parallelism: %v, %v", v, err)
	}
	_, err = s.Clone(t.Context(), api.Request{Operation: "clone.complete", WorkspaceID: "workspace", ConversationID: c.ID, TurnID: "conversation-first", Status: "succeeded"})
	if err != nil {
		t.Fatal(err)
	}
	v, err = s.Clone(t.Context(), api.Request{Operation: "clone.claim", WorkspaceID: "workspace", ConversationID: c.ID})
	if err != nil || !decodeCloneResponse(t, v).Fresh || decodeCloneResponse(t, v).Record.ID != "project-next" {
		t.Fatalf("conversation completion did not claim project queue: %v, %v", v, err)
	}
}

func TestProjectClonePreservesOpaqueRequestIDContract(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectFixture(t, s, "opaque-clone-request")
	q := projectCloneRequest(p.ID, "job")
	var fields map[string]any
	_ = json.Unmarshal(q.Value, &fields)
	fields["RequestID"] = "create:repo.v1/path\\segment"
	q.Value = encode(fields)
	for attempt := range 2 {
		v, err := s.Clone(t.Context(), q)
		if err != nil || decodeCloneResponse(t, v).Fresh != (attempt == 0) {
			t.Fatalf("opaque requestId no longer idempotent: %v %v", v, err)
		}
	}
}

func TestProjectCloneConcurrentQueueBoundAndIdempotency(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectFixture(t, s, "bounded-clones")
	var wg sync.WaitGroup
	failures := make(chan error, 30)
	for i := range 30 {
		wg.Go(func() {
			_, err := s.Clone(t.Context(), projectCloneRequest(p.ID, fmt.Sprintf("clone-%02d", i)))
			if err != nil && !errors.Is(err, ErrActive) {
				failures <- err
			}
		})
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatal(err)
	}
	var active, running int
	if err := s.db.QueryRow(`SELECT count(*),sum(json_extract(document,'$.state')='running') FROM repository_clone_queue`).Scan(&active, &running); err != nil || active != 20 || running != 2 {
		t.Fatalf("queue active/running=%d/%d: %v", active, running, err)
	}
	var id string
	if err := s.db.QueryRow(`SELECT id FROM repository_clone_queue LIMIT 1`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	request := projectCloneRequest(p.ID, id)
	v, err := s.Clone(t.Context(), request)
	if err != nil || decodeCloneResponse(t, v).Fresh || decodeCloneResponse(t, v).Record.ID != id {
		t.Fatalf("full queue lost idempotency: %v, %v", v, err)
	}
	var fields map[string]any
	_ = json.Unmarshal(request.Value, &fields)
	fields["RequestSHA256"] = "different"
	request.Value = encode(fields)
	if _, err = s.Clone(t.Context(), request); !errors.Is(err, ErrConflict) {
		t.Fatalf("different digest accepted: %v", err)
	}
}

func TestProjectCloneRestartOnlyInterruptsExpiredRunning(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectFixture(t, s, "restart-clones")
	for _, id := range []string{"running-lost", "running-live", "queued-next"} {
		if _, err := s.Clone(t.Context(), projectCloneRequest(p.ID, id)); err != nil {
			t.Fatal(err)
		}
	}
	root := s.root
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	q := api.Request{Operation: "clone.reconcile", WorkspaceID: "workspace"}
	v, err := s.Clone(t.Context(), q)
	if err != nil || decodeCloneResponse(t, v).Fresh {
		t.Fatalf("restart replayed an unknown running job: %v, %v", v, err)
	}
	if _, err = s.db.Exec(`UPDATE project_repository_clones SET document=json_set(document,'$.LeaseUntil',?) WHERE id='running-lost'`, time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	v, err = s.Clone(t.Context(), q)
	if err != nil || !decodeCloneResponse(t, v).Fresh || decodeCloneResponse(t, v).Record.ID != "queued-next" {
		t.Fatalf("reconcile missed local project queue: %v, %v", v, err)
	}
	var state string
	if err = s.db.QueryRow(`SELECT json_extract(document,'$.state') FROM project_repository_clones WHERE id='running-lost'`).Scan(&state); err != nil || state != "interrupted" {
		t.Fatalf("lost execution state=%s: %v", state, err)
	}
	q = api.Request{Operation: "clone.complete", WorkspaceID: "workspace", ProjectID: p.ID, TurnID: "running-lost", Status: "succeeded"}
	if _, err = s.Clone(t.Context(), q); !errors.Is(err, ErrConflict) {
		t.Fatalf("late completion overwrote interruption: %v", err)
	}
}

func TestProjectCloneRejectsWrongScopeAndArchivedAdmission(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectFixture(t, s, "guarded-clones")
	for _, change := range []func(*api.Request){
		func(q *api.Request) { q.WorkspaceID = "other-workspace" },
		func(q *api.Request) { q.ProjectID = "other-project" },
		func(q *api.Request) { q.ConversationID = "fabricated" },
		func(q *api.Request) {
			q.Value = json.RawMessage(strings.ReplaceAll(string(q.Value), `"owner"`, `"other-owner"`))
		},
	} {
		q := projectCloneRequest(p.ID, "wrong-scope")
		change(&q)
		if _, err := s.Clone(t.Context(), q); err == nil {
			t.Fatalf("wrong scope accepted: %+v", q)
		}
	}
	for _, id := range []string{"first", "second", "queued"} {
		if _, err := s.Clone(t.Context(), projectCloneRequest(p.ID, id)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`UPDATE projects SET archived=1 WHERE id=?`, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Clone(t.Context(), projectCloneRequest(p.ID, "after-archive")); !errors.Is(err, ErrConflict) {
		t.Fatalf("archived create: %v", err)
	}
	if _, err := s.Clone(t.Context(), api.Request{Operation: "clone.complete", WorkspaceID: "workspace", ProjectID: p.ID, TurnID: "first", Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	v, err := s.Clone(t.Context(), api.Request{Operation: "clone.reconcile", WorkspaceID: "workspace"})
	if err != nil || decodeCloneResponse(t, v).Fresh {
		t.Fatalf("archived project claimed: %v, %v", v, err)
	}
}

func TestSafeCloneURLPreservesSSHWithoutCredentials(t *testing.T) {
	t.Parallel()
	for _, remote := range []string{"git@git.example:team/repo.git", "ssh://git@git.example/team/repo.git", "ssh://git.example/team/repo.git", "https://git.example/team/repo.git"} {
		if !safeCloneURL(remote) {
			t.Fatalf("safe remote rejected: %s", remote)
		}
	}
	for _, remote := range []string{"ssh://git:secret@git.example/repo.git", "https://git.example/repo.git?token=secret", "https://git.example/repo.git#secret", "/tmp/repo.git"} {
		if safeCloneURL(remote) {
			t.Fatalf("unsafe remote accepted: %s", remote)
		}
	}
}

func TestProjectClonePersistsOnlySafeInputsAndFrozenBudget(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	p := createProjectFixture(t, s, "safe-clones")
	q := projectCloneRequest(p.ID, "safe")
	var fields map[string]any
	_ = json.Unmarshal(q.Value, &fields)
	fields["Token"], fields["stderr"], fields["LeaseOwner"] = "secret-token", "secret-stderr", "forged-worker"
	q.Value = encode(fields)
	before := time.Now().UTC()
	if _, err := s.Clone(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	var body []byte
	if err := s.db.QueryRow(`SELECT document FROM project_repository_clones WHERE id='safe'`).Scan(&body); err != nil {
		t.Fatal(err)
	}
	var saved struct {
		LeaseUntil  time.Time
		BudgetTotal string
	}
	if err := json.Unmarshal(body, &saved); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "secret") || strings.Contains(string(body), "forged-worker") || saved.BudgetTotal != "5m" || saved.LeaseUntil.Before(before.Add(5*time.Minute)) {
		t.Fatalf("unsafe input or budget changed: %s", body)
	}
	for _, completion := range []api.Request{
		{Operation: "clone.complete", WorkspaceID: "workspace", ProjectID: "wrong-project", TurnID: "safe", Status: "succeeded"},
		{Operation: "clone.complete", WorkspaceID: "workspace", ProjectID: p.ID, TurnID: "safe", Status: "failed", Title: "raw stderr secret-token"},
	} {
		if _, err := s.Clone(t.Context(), completion); err == nil {
			t.Fatalf("unsafe or wrong-scope completion accepted: %+v", completion)
		}
	}
	fields["id"], fields["RequestID"], fields["URL"] = "credential-url", "credential-url", "https://user:secret@git.example/repo.git"
	q.Value = encode(fields)
	if _, err := s.Clone(t.Context(), q); !errors.Is(err, ErrInvalid) {
		t.Fatalf("credential URL persisted: %v", err)
	}
}
