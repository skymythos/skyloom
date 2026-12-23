package agentconversation

import (
	"errors"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestFailedProjectPurgeDoesNotStarveOtherDispatch(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	target := f.record(t, "target-work")
	if _, err := f.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &target}); err != nil {
		t.Fatal(err)
	}
	keep := purgeIsolationDispatchFixture(t, f.store)
	other := keep.record(t, "keep-work")
	if _, err := keep.call(t.Context(), api.DispatchCreate, api.ProjectDispatchCommand{Record: &other}); err != nil {
		t.Fatal(err)
	}
	command := failIsolationProjectPurge(t, f.store, currentProjectFixture(t, f.store, f.authority.ProjectID))
	served := map[string]time.Time{}
	claimed, err := f.store.claimLocalDispatch(t.Context(), served)
	if err != nil || claimed.Operation.ID != other.Operation.ID {
		t.Fatalf("failed purge starved another project: claimed=%+v err=%v", claimed.Operation, err)
	}
	if _, err = f.store.claimLocalDispatch(t.Context(), served); !errors.Is(err, ErrNotFound) {
		t.Fatalf("purging dispatch was claimable: %v", err)
	}
	if _, err = f.store.db.ExecContext(t.Context(), `UPDATE project_dispatch_records SET document=document WHERE id=?`, target.Operation.ID); err == nil {
		t.Fatal("purging dispatch write fence was removed")
	}
	f.store.SetProjectPurgeWorkspace(&purgeTestWorkspace{remove: func(ProjectPurgePlan) error { return nil }})
	if value, err := f.store.ProjectOperation(t.Context(), command); err != nil || !value.(api.ProjectPurgeResult).Purged {
		t.Fatalf("original purge command could not resume: value=%v err=%v", value, err)
	}
	var count int
	if err = f.store.db.QueryRow(`SELECT count(*) FROM project_dispatch_records WHERE project=?`, keep.authority.ProjectID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("other project dispatch was removed: count=%d err=%v", count, err)
	}
}

func purgeIsolationDispatchFixture(t *testing.T, store *Store) dispatchRunnerFixture {
	t.Helper()
	project := createProjectFixture(t, store, "keep-project")
	parent := fixture("keep-parent").Conversation
	parent.ProjectID = project.ID
	parent.EnvironmentGeneration = 7
	parent, err := store.Prepare(t.Context(), parent)
	if err != nil {
		t.Fatal(err)
	}
	request := fixture(parent.ID)
	request.Conversation, request.CreateConversation = parent, false
	accepted, _, err := store.Accept(t.Context(), request, "keep-parent-source")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Start(t.Context(), parent.WorkspaceID, parent.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	authority := api.ProjectDispatchAuthority{OrganizationID: "org", UserID: store.owner, WorkspaceID: project.WorkspaceID, ProjectID: project.ID, ParentConversationID: parent.ID, Epoch: 1}
	f := dispatchRunnerFixture{store, authority, parent, accepted.Turn}
	if _, err = f.call(t.Context(), api.DispatchActivate, api.ProjectDispatchCommand{}); err != nil {
		t.Fatal(err)
	}
	return f
}
