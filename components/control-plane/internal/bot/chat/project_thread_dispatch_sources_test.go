package workspaceagent_test

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestProjectDispatchRootAdmissionIsTrustedAndReplaySafe(t *testing.T) {
	f, store, q := newDispatchFixture(t)
	calls := 0
	f.app.DispatchRootAdmission = func(_ context.Context, p iam.Principal, source workspaceagent.Turn, project string) error {
		calls++
		if p.SubjectID != f.principal.SubjectID || source.ID != f.turn.ID || source.ConversationID != q.ParentConversationID || project != q.ProjectID {
			t.Fatal("untrusted dispatch root source")
		}
		return nil
	}
	first, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.app.DispatchProjectThread(t.Context(), f.principal, q); err != nil || calls != 1 {
		t.Fatalf("reopened root on replay: %d %v", calls, err)
	}
	sources, err := f.app.ListPendingProjectThreadDispatchSources(t.Context(), f.principal, q.WorkspaceID, q.ProjectID, q.ParentConversationID)
	if err != nil || len(sources) != 1 || sources[0].SourceTurnID != f.turn.ID || sources[0].RequestSHA256 != first.RequestSHA256 {
		t.Fatalf("trusted sources=%+v %v", sources, err)
	}
	for _, phase := range []string{"awaiting_approval", "blocked", "cancel_requested", "accepted", "settled", "cancelled", "rejected", "planned"} {
		record, err := store.GetDispatch(t.Context(), first.ID)
		if err != nil {
			t.Fatal(err)
		}
		record.Operation.Phase = phase
		if _, err = store.SaveDispatch(t.Context(), record, record.Operation.Revision, 0, true); err != nil {
			t.Fatal(err)
		}
		sources, err = f.app.ListPendingProjectThreadDispatchSources(t.Context(), f.principal, q.WorkspaceID, q.ProjectID, q.ParentConversationID)
		expected := 1
		if phase == "settled" || phase == "cancelled" || phase == "rejected" || phase == "planned" {
			expected = 0
		}
		if err != nil || len(sources) != expected {
			t.Fatalf("%s sources=%+v err=%v", phase, sources, err)
		}
	}
	denied := f.principal
	denied.WorkspaceIDs = nil
	denied.Memberships = nil
	if _, err = f.app.ListPendingProjectThreadDispatchSources(t.Context(), denied, q.WorkspaceID, q.ProjectID, q.ParentConversationID); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("revoked principal=%v", err)
	}
}

func TestProjectDispatchRootAdmissionFailureLeavesNoIntent(t *testing.T) {
	f, store, q := newDispatchFixture(t)
	sentinel := errors.New("root authority unavailable")
	f.app.DispatchRootAdmission = func(context.Context, iam.Principal, workspaceagent.Turn, string) error { return sentinel }
	if _, err := f.app.DispatchProjectThread(t.Context(), f.principal, q); !errors.Is(err, sentinel) {
		t.Fatalf("hook error=%v", err)
	}
	records, err := store.ListDispatches(t.Context(), f.principal.SubjectID, q.WorkspaceID, q.ProjectID, q.ParentConversationID)
	if err != nil || len(records) != 0 {
		t.Fatalf("failed root admitted intent: %+v %v", records, err)
	}
	f.repo.Mu.Lock()
	turn := f.repo.Turns[f.turn.ID]
	turn.WorkMode = workspaceagent.WorkModePlan
	f.repo.Turns[f.turn.ID] = turn
	f.repo.Mu.Unlock()
	plan, err := f.app.DispatchProjectThread(t.Context(), f.principal, q)
	if err != nil || plan.Phase != "planned" {
		t.Fatalf("Plan attempted root admission: %+v %v", plan, err)
	}
}

func TestProjectDispatchSourceQueryKeepsScopeAndOptionalModuleBoundaries(t *testing.T) {
	f, _, q := newDispatchFixture(t)
	if _, err := f.app.ListPendingProjectThreadDispatchSources(t.Context(), f.principal, q.WorkspaceID, q.ProjectID, "bad\x00parent"); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("invalid scope accepted: %v", err)
	}
	(*f.app.DispatchesPtrForTest()) = nil
	sources, err := f.app.ListPendingProjectThreadDispatchSources(t.Context(), f.principal, q.WorkspaceID, q.ProjectID, q.ParentConversationID)
	if err != nil || len(sources) != 0 {
		t.Fatalf("uninstalled module invented obligations: %+v %v", sources, err)
	}
	record := dispatchTestRecord("source-scope")
	record.SourceTurn = "trusted"
	record.Operation.UserID = f.principal.SubjectID
	record.Operation.OrganizationID = workspaceagent.DispatchOrganization(f.principal, q.WorkspaceID)
	record.Operation.WorkspaceID = q.WorkspaceID
	record.Operation.ProjectID = q.ProjectID
	record.Operation.ParentConversationID = q.ParentConversationID
	record.Operation.OrganizationID = "foreign-org"
	if _, include, err := workspaceagent.DispatchSourceForScope(record, f.principal, q.WorkspaceID, q.ProjectID, q.ParentConversationID); err != nil || include {
		t.Fatalf("foreign organization leaked source: %v %v", include, err)
	}
	record.Operation.OrganizationID = workspaceagent.DispatchOrganization(f.principal, q.WorkspaceID)
	record.Operation.ParentConversationID = "foreign-parent"
	if _, _, err := workspaceagent.DispatchSourceForScope(record, f.principal, q.WorkspaceID, q.ProjectID, q.ParentConversationID); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("malformed persisted scope accepted: %v", err)
	}
}
