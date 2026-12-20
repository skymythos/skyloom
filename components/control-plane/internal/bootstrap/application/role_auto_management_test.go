package application

import (
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	roleimhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/roleim"
	"testing"
)

func TestAutoManagementKeepsOwnerScopeAndRevalidatesResume(t *testing.T) {
	t.Parallel()
	a, root, _, _, _, p := autoRuntimeFixture(t)
	q := roleimhttp.RunControl{WorkspaceID: root.WorkspaceID, ConversationID: root.ConversationID, RootID: root.ID, Revision: root.Revision, Action: "pause"}
	if err := a.ControlRun(t.Context(), identity.Principal{SubjectID: "foreign"}, q); !errors.Is(err, collaborationrun.ErrForbidden) {
		t.Fatalf("foreign pause: %v", err)
	}
	if err := a.ControlRun(t.Context(), p, q); err != nil {
		t.Fatal(err)
	}
	list, err := a.ListRuns(t.Context(), p, root.WorkspaceID, root.ConversationID)
	if err != nil || len(list) != 1 || list[0].State != collaborationrun.RootPaused {
		t.Fatalf("status: %+v %v", list, err)
	}
	q.Action = "resume"
	q.Revision = list[0].Revision
	users := a.authority.principals.(*autoPrincipals)
	users.err = identity.ErrAuthenticationFailed
	if err = a.ControlRun(t.Context(), p, q); err == nil {
		t.Fatal("unavailable authority resumed root")
	}
	if current, _ := a.repo.GetRoot(t.Context(), root.ID); current.State != collaborationrun.RootPaused {
		t.Fatal("failure changed state")
	}
	users.err = nil
	if err = a.ControlRun(t.Context(), p, q); err != nil {
		t.Fatal(err)
	}
	q.Action = "cancel"
	if err = a.ControlRun(t.Context(), p, q); err != nil {
		t.Fatal(err)
	}
	if current, _ := a.repo.GetRoot(t.Context(), root.ID); current.State != collaborationrun.RootCancelling {
		t.Fatal("cancel forged parent exit")
	}
}
