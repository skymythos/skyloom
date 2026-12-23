package agentconversation

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestFailedProjectPurgeDoesNotBlockOtherCloneMaintenance(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"project", "legacy", "conversation"} {
		for _, state := range []string{"queued", "expired"} {
			t.Run(kind+"-"+state, func(t *testing.T) {
				s := openTest(t)
				target := createProjectFixture(t, s, "target-project")
				keep := createProjectFixture(t, s, "keep-project")
				seedPurgeIsolationClone(t, s, target, kind, "target-clone", state)
				command := failIsolationProjectPurge(t, s, target)
				value, err := s.Clone(t.Context(), projectCloneRequest(keep.ID, "keep-clone"))
				if err != nil || !decodeCloneResponse(t, value).Fresh {
					t.Fatalf("failed purge blocked unrelated clone: value=%v err=%v", value, err)
				}
				expected := state
				if state == "expired" {
					expected = "running"
				}
				if got := cloneState(t, s, "target-clone"); got != expected {
					t.Fatalf("global maintenance changed fenced clone: got=%s want=%s", got, expected)
				}
				s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return nil }})
				if _, err = s.ProjectOperation(t.Context(), command); err != nil {
					t.Fatalf("original purge could not resume: %v", err)
				}
				if got := cloneState(t, s, "keep-clone"); got != "running" {
					t.Fatalf("purge changed unrelated clone: %s", got)
				}
			})
		}
	}
}

func TestFailedProjectPurgeDoesNotConsumeOtherCloneCapacity(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"project", "legacy", "conversation"} {
		for _, operation := range []string{"create", "claim"} {
			t.Run(kind+"-"+operation, func(t *testing.T) {
				s := openTest(t)
				target := createProjectFixture(t, s, "target-project")
				keep := createProjectFixture(t, s, "keep-project")
				for i := range 2 {
					seedPurgeIsolationClone(t, s, target, kind, fmt.Sprintf("target-%d", i), "running")
				}
				request := projectCloneRequest(keep.ID, "keep-clone")
				if operation == "claim" {
					seedPurgeIsolationClone(t, s, keep, "project", "keep-clone", "queued")
					request = api.Request{Operation: "clone.reconcile", WorkspaceID: keep.WorkspaceID}
				}
				failIsolationProjectPurge(t, s, target)
				value, err := s.Clone(t.Context(), request)
				if err != nil {
					t.Fatal(err)
				}
				result := decodeCloneResponse(t, value)
				if !result.Fresh || result.Record.ID != "keep-clone" {
					t.Fatalf("fenced clones consumed live capacity: %+v", result)
				}
			})
		}
	}
}

func TestFailedProjectPurgeDoesNotConsumeOtherCloneQueueLimit(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	target := createProjectFixture(t, s, "target-project")
	keep := createProjectFixture(t, s, "keep-project")
	for i := range 20 {
		seedPurgeIsolationClone(t, s, target, "project", fmt.Sprintf("target-%d", i), "queued")
	}
	failIsolationProjectPurge(t, s, target)
	value, err := s.Clone(t.Context(), projectCloneRequest(keep.ID, "keep-clone"))
	if err != nil || !decodeCloneResponse(t, value).Fresh {
		t.Fatalf("fenced queue filled unrelated admission: value=%v err=%v", value, err)
	}
}

func seedPurgeIsolationClone(t *testing.T, s *Store, project api.Project, kind, id, state string) {
	t.Helper()
	request := projectCloneRequest(project.ID, id)
	if kind == "conversation" {
		conversation := fixture("parent-" + project.ID).Conversation
		conversation.ProjectID = project.ID
		conversation.EnvironmentGeneration = 7
		if _, err := s.Prepare(t.Context(), conversation); err != nil {
			t.Fatal(err)
		}
		request = projectCloneRequest("", id)
		var fields map[string]any
		_ = json.Unmarshal(request.Value, &fields)
		fields["ConversationID"] = conversation.ID
		request.ConversationID, request.Value = conversation.ID, encode(fields)
	}
	var fields map[string]any
	if err := json.Unmarshal(request.Value, &fields); err != nil {
		t.Fatal(err)
	}
	fields["state"], fields["revision"] = state, 1
	fields["LeaseUntil"] = time.Now().UTC().Add(time.Hour)
	if state == "expired" {
		fields["state"] = "running"
		fields["LeaseUntil"] = time.Now().UTC().Add(-time.Hour)
	}
	var err error
	switch kind {
	case "project":
		_, err = s.db.Exec(`INSERT INTO project_repository_clones(id,project,revision,document) VALUES(?,?,1,?)`, id, project.ID, encode(fields))
	case "legacy":
		_, err = s.db.Exec(`INSERT INTO legacy_project_repository_clones(id,project,workspace,revision,document) VALUES(?,?,?,1,?)`, id, project.ID, project.WorkspaceID, encode(fields))
	case "conversation":
		_, err = s.db.Exec(`INSERT INTO collaboration(id,conversation,kind,revision,document) VALUES(?,?,'clone',1,?)`, id, request.ConversationID, encode(fields))
	}
	if err != nil {
		t.Fatal(err)
	}
}

func failIsolationProjectPurge(t *testing.T, s *Store, project api.Project) api.Request {
	t.Helper()
	project = archivePurgeFixture(t, s, project)
	failure := errors.New("injected cleanup failure")
	s.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return failure }})
	command := purgeRequest(project)
	if _, err := s.ProjectOperation(t.Context(), command); !errors.Is(err, failure) {
		t.Fatalf("purge did not reach cleanup: %v", err)
	}
	return command
}
