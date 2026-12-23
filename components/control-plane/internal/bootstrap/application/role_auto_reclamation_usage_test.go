package application

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type lateReclamationUsage struct {
	a           *roleAutoRuntime
	stopped     bool
	reads       uint64
	waits       int
	cancels     int
	finalErr    error
	finalStatus string
}

func (f *lateReclamationUsage) InspectRegisteredTurn(ctx context.Context, ref conversationworkspace.RegisteredTurn) (api.TurnExecution, error) {
	if _, err := f.a.authorizeExecutionReclamation(ctx, ref); err != nil {
		return api.TurnExecution{}, err
	}
	f.reads++
	tokens, status := 7, "canceled"
	if f.stopped {
		if f.finalErr != nil {
			return api.TurnExecution{}, f.finalErr
		}
		tokens = 99
		if f.finalStatus != "" {
			status = f.finalStatus
		}
	}
	return api.TurnExecution{UserID: ref.OwnerUserID, WorkspaceID: ref.WorkspaceID, ConversationID: ref.ConversationID, TurnID: ref.TurnID, Status: status, RuntimeGeneration: ref.Generation, Usage: []api.TurnUsage{{Sequence: f.reads, Kind: "usage", InputTokens: tokens}}}, nil
}

func (f *lateReclamationUsage) CancelRegisteredTurn(context.Context, conversationworkspace.RegisteredTurn, uint64) error {
	f.cancels++
	return collaborationrun.ErrInvalid
}

func (f *lateReclamationUsage) WaitRegisteredTurnStopped(ctx context.Context, ref conversationworkspace.RegisteredTurn) (api.TurnStopped, error) {
	if _, err := f.a.authorizeExecutionReclamation(ctx, ref); err != nil {
		return api.TurnStopped{}, err
	}
	f.waits++
	f.stopped = true
	return api.TurnStopped{Stopped: true, WorkspaceID: ref.WorkspaceID, ConversationID: ref.ConversationID, TurnID: ref.TurnID, RuntimeGeneration: ref.Generation, Status: "canceled"}, nil
}

func TestThreadWorkReclamationReadsFinalUsageAfterVerifiedExecutorExit(t *testing.T) {
	t.Parallel()
	a, chat, _, root, _ := newThreadMainFixture(t)
	q := workspaceagent.AcceptRequest{Conversation: chat.child.Conversation, Turn: chat.child.Turns[0]}
	q.Job.IdempotencyKey = "late-usage"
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
	facts := &lateReclamationUsage{a: a}
	a.reclamation = facts
	if err = a.advanceThreadExecution(t.Context(), value); err != nil {
		t.Fatal(err)
	}
	settled, err := a.repo.ThreadExecution(t.Context(), value.ID)
	var usage []api.TurnUsage
	if err != nil || json.Unmarshal(settled.RawUsage, &usage) != nil || len(usage) != 1 || usage[0].InputTokens != 99 || facts.reads != 2 || !facts.stopped {
		t.Fatal("wait-before-exit usage became permanent", settled, facts, err)
	}
	current, err := a.repo.GetRoot(t.Context(), root.ID)
	if err != nil || current.ActiveCount != 0 || current.SettledTokens != 0 || current.SettledCostMicros != 0 {
		t.Fatal(current, err)
	}
}

func TestThreadWorkReclamationRejectsUnverifiedPostExitSnapshot(t *testing.T) {
	t.Parallel()
	inspectionFailure := errors.New("post-exit inspection unavailable")
	for _, scenario := range []struct {
		name        string
		finalErr    error
		finalStatus string
		want        error
	}{
		{name: "inspection-error", finalErr: inspectionFailure, want: inspectionFailure},
		{name: "terminal-status-changed", finalStatus: "failed", want: collaborationrun.ErrExecutionUnverifiable},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			a, registered, root := newReclamationFailureFixture(t)
			facts := &lateReclamationUsage{a: a, finalErr: scenario.finalErr, finalStatus: scenario.finalStatus}
			a.reclamation = facts
			if err := a.reclaimThreadExecution(t.Context(), registered); !errors.Is(err, scenario.want) {
				t.Fatalf("error = %v, want %v", err, scenario.want)
			}
			if facts.reads != 2 || facts.waits != 1 || facts.cancels != 0 || !facts.stopped {
				t.Fatal("post-exit observation did not follow verified wait", facts)
			}
			current, err := a.repo.ThreadExecution(t.Context(), registered.ID)
			if err != nil || current.Revision != registered.Revision || current.State != registered.State || current.TerminalStatus != registered.TerminalStatus || string(current.RawUsage) != string(registered.RawUsage) {
				t.Fatal("unverified observation changed execution settlement", current, err)
			}
			currentRoot, err := a.repo.GetRoot(t.Context(), root.ID)
			if err != nil || currentRoot.Revision != root.Revision || currentRoot.State != root.State || currentRoot.ActiveCount != root.ActiveCount || currentRoot.SettledTokens != root.SettledTokens || currentRoot.SettledCostMicros != root.SettledCostMicros {
				t.Fatal("unverified observation changed root or released its slot", currentRoot, err)
			}
		})
	}
}
