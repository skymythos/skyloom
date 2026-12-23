package application

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type failingReclamationInspection struct {
	err   error
	calls [3]int
}

func (f *failingReclamationInspection) InspectRegisteredTurn(context.Context, conversationworkspace.RegisteredTurn) (api.TurnExecution, error) {
	f.calls[0]++
	return api.TurnExecution{}, f.err
}

func (f *failingReclamationInspection) CancelRegisteredTurn(context.Context, conversationworkspace.RegisteredTurn, uint64) error {
	f.calls[1]++
	return f.err
}

func (f *failingReclamationInspection) WaitRegisteredTurnStopped(context.Context, conversationworkspace.RegisteredTurn) (api.TurnStopped, error) {
	f.calls[2]++
	return api.TurnStopped{}, f.err
}

func newReclamationFailureFixture(t *testing.T) (*roleAutoRuntime, collaborationrun.ThreadExecution, collaborationrun.Root) {
	t.Helper()
	a, chat, _, root, _ := newThreadMainFixture(t)
	q := workspaceagent.AcceptRequest{Conversation: chat.child.Conversation, Turn: chat.child.Turns[0]}
	q.Job.IdempotencyKey = "reclamation-failure"
	_, ticket, err := a.AdmitThreadWork(t.Context(), q, root.SourceTurnID, q.Job.IdempotencyKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = a.repo.RequestStop(t.Context(), root.ID, collaborationrun.StopCancel, "stop"); err != nil {
		t.Fatal(err)
	}
	value, err := a.repo.ThreadExecution(t.Context(), ticket.ID)
	if err != nil {
		t.Fatal(err)
	}
	root, err = a.repo.GetRoot(t.Context(), root.ID)
	if err != nil || root.ActiveCount != 1 || value.State != collaborationrun.ThreadCancelRequested {
		t.Fatal("missing registered cancellation obligation", root, value, err)
	}
	return a, value, root
}

func TestReclaimThreadExecutionErrorsPreserveRegisteredObligation(t *testing.T) {
	t.Parallel()
	inspectionFailure := errors.New("registered runtime inspection unavailable")
	for _, scenario := range []struct {
		name     string
		want     error
		inspects int
	}{
		{name: "nil-reclaimer", want: collaborationrun.ErrAuthorityDependency},
		{name: "invalid-frozen-target", want: collaborationrun.ErrTargetMismatch},
		{name: "inspection-failure", want: inspectionFailure, inspects: 1},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			a, registered, root := newReclamationFailureFixture(t)
			port := &failingReclamationInspection{err: inspectionFailure}
			a.reclamation = port
			input := registered
			switch scenario.name {
			case "nil-reclaimer":
				a.reclamation = nil
			case "invalid-frozen-target":
				input.Target.Generation = 0
			}
			if err := a.reclaimThreadExecution(t.Context(), input); !errors.Is(err, scenario.want) {
				t.Fatalf("error = %v, want %v", err, scenario.want)
			}
			if port.calls != [3]int{scenario.inspects, 0, 0} {
				t.Fatal("unexpected inspect/cancel/wait calls", port.calls)
			}
			current, err := a.repo.ThreadExecution(t.Context(), registered.ID)
			if err != nil || current.Revision != registered.Revision || current.State != registered.State || current.TerminalStatus != registered.TerminalStatus || string(current.RawUsage) != string(registered.RawUsage) {
				t.Fatal("failed reclamation changed execution settlement", current, err)
			}
			currentRoot, err := a.repo.GetRoot(t.Context(), root.ID)
			if err != nil || currentRoot.Revision != root.Revision || currentRoot.State != root.State || currentRoot.ActiveCount != root.ActiveCount {
				t.Fatal("failed reclamation changed root or released its slot", currentRoot, err)
			}
		})
	}
}
