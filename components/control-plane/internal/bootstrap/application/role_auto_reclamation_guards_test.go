package application

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type reclamationObservation struct {
	status string
	err    error
}

type scriptedReclamation struct {
	a            *roleAutoRuntime
	observations []reclamationObservation
	inspected    []conversationworkspace.RegisteredTurn
	calls        [3]int
	waitErr      error
	alterProof   func(*api.TurnStopped)
}

func (f *scriptedReclamation) InspectRegisteredTurn(ctx context.Context, ref conversationworkspace.RegisteredTurn) (api.TurnExecution, error) {
	f.calls[0]++
	f.inspected = append(f.inspected, ref)
	if _, err := f.a.authorizeExecutionReclamation(ctx, ref); err != nil {
		return api.TurnExecution{}, err
	}
	if len(f.observations) == 0 {
		return api.TurnExecution{}, collaborationrun.ErrInvalid
	}
	observation := f.observations[0]
	f.observations = f.observations[1:]
	return api.TurnExecution{UserID: ref.OwnerUserID, WorkspaceID: ref.WorkspaceID, ConversationID: ref.ConversationID, TurnID: ref.TurnID, Status: observation.status, RuntimeGeneration: ref.Generation}, observation.err
}

func (f *scriptedReclamation) CancelRegisteredTurn(context.Context, conversationworkspace.RegisteredTurn, uint64) error {
	f.calls[1]++
	return collaborationrun.ErrInvalid
}

func (f *scriptedReclamation) WaitRegisteredTurnStopped(ctx context.Context, ref conversationworkspace.RegisteredTurn) (api.TurnStopped, error) {
	f.calls[2]++
	if _, err := f.a.authorizeExecutionReclamation(ctx, ref); err != nil {
		return api.TurnStopped{}, err
	}
	proof := api.TurnStopped{Stopped: true, WorkspaceID: ref.WorkspaceID, ConversationID: ref.ConversationID, TurnID: ref.TurnID, RuntimeGeneration: ref.Generation, Status: "canceled"}
	if f.alterProof != nil {
		f.alterProof(&proof)
	}
	return proof, f.waitErr
}

func assertReclamationObligationUnchanged(t *testing.T, a *roleAutoRuntime, registered collaborationrun.ThreadExecution, root collaborationrun.Root) {
	t.Helper()
	current, err := a.repo.ThreadExecution(t.Context(), registered.ID)
	if err != nil || current.Revision != registered.Revision || current.State != registered.State || current.Target != registered.Target || current.TerminalStatus != registered.TerminalStatus || string(current.RawUsage) != string(registered.RawUsage) {
		t.Fatal("rejected reclamation changed execution settlement", current, err)
	}
	currentRoot, err := a.repo.GetRoot(t.Context(), root.ID)
	if err != nil || currentRoot.Revision != root.Revision || currentRoot.State != root.State || currentRoot.ActiveCount != root.ActiveCount || currentRoot.SettledTokens != root.SettledTokens || currentRoot.SettledCostMicros != root.SettledCostMicros {
		t.Fatal("rejected reclamation changed root or released its slot", currentRoot, err)
	}
}

func TestReclaimedWaitProofRejectsEveryUnverifiedExitWithoutSettlement(t *testing.T) {
	t.Parallel()
	waitFailure := errors.New("registered wait unavailable")
	for _, scenario := range []struct {
		name, status string
		waitErr      error
		alter        func(*api.TurnStopped)
		want         error
		waits        int
	}{
		{name: "nonterminal", status: "running", want: collaborationrun.ErrExecutionUnverifiable},
		{name: "wait-error", status: "canceled", waitErr: waitFailure, want: waitFailure, waits: 1},
		{name: "not-stopped", status: "canceled", alter: func(p *api.TurnStopped) { p.Stopped = false }, want: collaborationrun.ErrExecutionUnverifiable, waits: 1},
		{name: "status", status: "canceled", alter: func(p *api.TurnStopped) { p.Status = "failed" }, want: collaborationrun.ErrExecutionUnverifiable, waits: 1},
		{name: "workspace", status: "canceled", alter: func(p *api.TurnStopped) { p.WorkspaceID = "foreign" }, want: collaborationrun.ErrExecutionUnverifiable, waits: 1},
		{name: "conversation", status: "canceled", alter: func(p *api.TurnStopped) { p.ConversationID = "foreign" }, want: collaborationrun.ErrExecutionUnverifiable, waits: 1},
		{name: "turn", status: "canceled", alter: func(p *api.TurnStopped) { p.TurnID = "foreign" }, want: collaborationrun.ErrExecutionUnverifiable, waits: 1},
		{name: "generation", status: "canceled", alter: func(p *api.TurnStopped) { p.RuntimeGeneration++ }, want: collaborationrun.ErrExecutionUnverifiable, waits: 1},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			a, registered, root := newReclamationFailureFixture(t)
			port := &scriptedReclamation{a: a, waitErr: scenario.waitErr, alterProof: scenario.alter}
			a.reclamation = port
			ref, err := registeredThreadTurn(registered, conversationworkspace.ReclaimThread)
			if err != nil {
				t.Fatal(err)
			}
			if err = a.waitReclaimedTurn(t.Context(), ref, scenario.status); !errors.Is(err, scenario.want) {
				t.Fatalf("direct wait error = %v, want %v", err, scenario.want)
			}
			if err = a.settleReclaimedThread(t.Context(), registered, ref, api.TurnExecution{Status: scenario.status}); !errors.Is(err, scenario.want) {
				t.Fatalf("settlement error = %v, want %v", err, scenario.want)
			}
			if port.calls != [3]int{0, 0, 2 * scenario.waits} {
				t.Fatal("invalid exit reached inspection, cancel or unexpected wait", port.calls)
			}
			assertReclamationObligationUnchanged(t, a, registered, root)
		})
	}
}

func TestUnstartedThreadRequiresSourceExitAndAbsentChildDespiteRaces(t *testing.T) {
	t.Parallel()
	dependencyFailure := errors.New("registered observation unavailable")
	missing := reclamationObservation{err: conversationworkspace.ErrNotFound}
	stopped := reclamationObservation{status: "canceled"}
	for _, scenario := range []struct {
		name  string
		reads []reclamationObservation
		wait  error
		want  error
		calls [3]int
	}{
		{name: "source-inspection-error", reads: []reclamationObservation{missing, {err: dependencyFailure}}, want: dependencyFailure, calls: [3]int{2, 0, 0}},
		{name: "source-queued", reads: []reclamationObservation{missing, {status: "queued"}}, calls: [3]int{2, 0, 0}},
		{name: "source-running", reads: []reclamationObservation{missing, {status: "running"}}, calls: [3]int{2, 0, 0}},
		{name: "source-wait-error", reads: []reclamationObservation{missing, stopped}, wait: dependencyFailure, want: dependencyFailure, calls: [3]int{2, 0, 1}},
		{name: "child-reappeared", reads: []reclamationObservation{missing, stopped, {status: "running"}}, calls: [3]int{3, 0, 1}},
		{name: "child-recheck-error", reads: []reclamationObservation{missing, stopped, {err: dependencyFailure}}, want: dependencyFailure, calls: [3]int{3, 0, 1}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			a, registered, root := newReclamationFailureFixture(t)
			port := &scriptedReclamation{a: a, observations: scenario.reads, waitErr: scenario.wait}
			a.reclamation = port
			if err := a.reclaimThreadExecution(t.Context(), registered); !errors.Is(err, scenario.want) {
				t.Fatalf("error = %v, want %v", err, scenario.want)
			}
			if port.calls != scenario.calls || port.inspected[0].Kind != conversationworkspace.ReclaimThread || port.inspected[1].Kind != conversationworkspace.ReclaimThreadSource {
				t.Fatal("unknown execution skipped its registered source", port.calls, port.inspected)
			}
			if len(port.inspected) == 3 && port.inspected[2].Kind != conversationworkspace.ReclaimThread {
				t.Fatal("source exit did not recheck original child", port.inspected)
			}
			assertReclamationObligationUnchanged(t, a, registered, root)
		})
	}
}

func TestReclaimedCoordinatorFailuresNeverCompleteItsRegistration(t *testing.T) {
	t.Parallel()
	inspectionFailure := errors.New("registered mother observation unavailable")
	for _, scenario := range []struct {
		name string
		want error
	}{
		{name: "already-terminal"},
		{name: "nil-reclaimer", want: collaborationrun.ErrAuthorityDependency},
		{name: "inspection-error", want: inspectionFailure},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			a, registered, root := newReclamationFailureFixture(t)
			parent, err := a.repo.Coordinator(t.Context(), root.ID)
			if err != nil {
				t.Fatal(err)
			}
			if scenario.name == "already-terminal" {
				if err = a.repo.CompleteCoordinator(t.Context(), parent.ID); err != nil {
					t.Fatal(err)
				}
				parent, err = a.repo.Coordinator(t.Context(), root.ID)
				if err != nil {
					t.Fatal(err)
				}
			}
			root, err = a.repo.GetRoot(t.Context(), root.ID)
			if err != nil {
				t.Fatal(err)
			}
			port := &scriptedReclamation{a: a, observations: []reclamationObservation{{err: inspectionFailure}}}
			a.reclamation = port
			inspects := 0
			switch scenario.name {
			case "nil-reclaimer":
				a.reclamation = nil
			case "inspection-error":
				inspects = 1
			}
			if err = a.reclaimNativeCoordinator(t.Context(), root, parent); !errors.Is(err, scenario.want) || port.calls != [3]int{inspects, 0, 0} {
				t.Fatal("mother failure advanced execution", err, port.calls)
			}
			current, err := a.repo.Coordinator(t.Context(), root.ID)
			if err != nil || !reflect.DeepEqual(parent, current) {
				t.Fatal("mother registration changed without verified exit", current, err)
			}
			assertReclamationObligationUnchanged(t, a, registered, root)
		})
	}
}

func TestReclaimedThreadNormalizesNilUsageWithoutSharedCharges(t *testing.T) {
	t.Parallel()
	a, registered, root := newReclamationFailureFixture(t)
	port := &scriptedReclamation{a: a, observations: []reclamationObservation{{status: "canceled"}, {status: "canceled"}}}
	a.reclamation = port
	if err := a.reclaimThreadExecution(t.Context(), registered); err != nil {
		t.Fatal(err)
	}
	current, err := a.repo.ThreadExecution(t.Context(), registered.ID)
	if err != nil || current.State != collaborationrun.ThreadTerminal || current.TerminalStatus != "canceled" || current.Revision != registered.Revision+1 || string(current.RawUsage) != "[]" || port.calls != [3]int{2, 0, 1} {
		t.Fatal("nil usage was not settled as an empty fact list", current, port.calls, err)
	}
	currentRoot, err := a.repo.GetRoot(t.Context(), root.ID)
	if err != nil || currentRoot.ActiveCount != 0 || currentRoot.SettledTokens != root.SettledTokens || currentRoot.SettledCostMicros != root.SettledCostMicros {
		t.Fatal("nil usage invented shared charges or retained the slot", currentRoot, err)
	}
}
