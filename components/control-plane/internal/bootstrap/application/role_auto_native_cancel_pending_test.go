package application

import (
	"context"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type pendingNativeReclaimer struct {
	failingReclamationInspection
	revokeError, afterError error
	revocations             int
	acceptedAfterRevoke     bool
}

func (f *pendingNativeReclaimer) InspectRegisteredTurn(context.Context, conversationworkspace.RegisteredTurn) (api.TurnExecution, error) {
	f.calls[0]++
	if f.revocations > 0 && f.acceptedAfterRevoke {
		return api.TurnExecution{Status: "running"}, nil
	}
	if f.revocations > 0 && f.afterError != nil {
		return api.TurnExecution{}, f.afterError
	}
	if f.err != nil {
		return api.TurnExecution{}, f.err
	}
	return api.TurnExecution{}, conversationworkspace.ErrNotFound
}

func (f *pendingNativeReclaimer) RevokeRegisteredContinuation(_ context.Context, ref conversationworkspace.RegisteredTurn, ids []string) error {
	f.revocations++
	if ref.Kind != conversationworkspace.ReclaimCoordinator || ref.ContinuationID != "thread-batch" || len(ids) != 1 || ids[0] != "thread-receipt" {
		return collaborationrun.ErrForbidden
	}
	return f.revokeError
}

func pendingNativeCancellationFixture(t *testing.T) (*roleAutoRuntime, collaborationrun.Root, collaborationrun.CoordinatorActivation) {
	t.Helper()
	a, chat, p, root, batch := newThreadMainFixture(t)
	a.conversations = &nativeAdmissionFault{threadMainCatalog: chat, findErrorAt: 1}
	if _, err := a.HandleBatch(t.Context(), p, batch); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	activation, err := a.repo.Coordinator(t.Context(), root.ID)
	if err != nil {
		t.Fatal(err)
	}
	root, err = a.service.CancelRoot(t.Context(), p, root.ID, "owner")
	if err != nil {
		t.Fatal(err)
	}
	return a, root, activation
}

func TestUnacceptedNativeCancellationKeepsUnknownOrBusyAdmissions(t *testing.T) {
	t.Parallel()
	for _, scenario := range []struct {
		name                  string
		initial, revoke, last error
		revocations           int
	}{
		{name: "initial-inspection-unknown", initial: context.DeadlineExceeded},
		{name: "revocation-response-unknown", revoke: context.DeadlineExceeded, revocations: 1},
		{name: "native-busy-or-accepted", revoke: conversationworkspace.ErrConflict, revocations: 1},
		{name: "final-inspection-unknown", last: context.DeadlineExceeded, revocations: 1},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			a, root, activation := pendingNativeCancellationFixture(t)
			port := &pendingNativeReclaimer{failingReclamationInspection: failingReclamationInspection{err: scenario.initial}, revokeError: scenario.revoke, afterError: scenario.last}
			a.reclamation = port
			if err := a.reclaimNativeCoordinator(t.Context(), root, activation); err == nil {
				t.Fatal("unknown cancellation was declared stopped")
			}
			current, _ := a.repo.GetRoot(t.Context(), root.ID)
			parent, _ := a.repo.Coordinator(t.Context(), root.ID)
			if current.State != collaborationrun.RootCancelling || parent.State == "terminal" || port.revocations != scenario.revocations {
				t.Fatalf("unknown admission lost its obligation: root=%+v parent=%+v revocations=%d", current, parent, port.revocations)
			}
		})
	}
}

func TestUnacceptedNativeCancellationRecoversLostRevocationResponse(t *testing.T) {
	t.Parallel()
	a, root, activation := pendingNativeCancellationFixture(t)
	port := &pendingNativeReclaimer{revokeError: context.DeadlineExceeded}
	a.reclamation = port
	if err := a.reclaimNativeCoordinator(t.Context(), root, activation); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	port.revokeError = nil
	if err := a.reclaimNativeCoordinator(t.Context(), root, activation); err != nil {
		t.Fatal(err)
	}
	current, _ := a.repo.GetRoot(t.Context(), root.ID)
	if current.State != collaborationrun.RootCancelled || current.ActiveCount != 0 || port.revocations != 2 {
		t.Fatalf("stable revocation did not recover: %+v attempts=%d", current, port.revocations)
	}
}

func TestUnacceptedNativeCancellationRejectsMissingProofOrLateExecution(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"revocation-unavailable", "missing-continuation", "unregistered-receipts", "execution-after-revocation"} {
		t.Run(scenario, func(t *testing.T) {
			a, root, parent := pendingNativeCancellationFixture(t)
			continuationID := parent.ContinuationID
			port := &pendingNativeReclaimer{}
			a.reclamation = port
			want := collaborationrun.ErrAuthorityDependency
			wantRevocations := 0
			switch scenario {
			case "revocation-unavailable":
				a.reclamation = &failingReclamationInspection{err: conversationworkspace.ErrNotFound}
			case "missing-continuation":
				parent.ContinuationID = ""
			case "unregistered-receipts":
				parent.ContinuationID, want = "unregistered-batch", collaborationrun.ErrExecutionUnverifiable
			case "execution-after-revocation":
				port.acceptedAfterRevoke = true
				want, wantRevocations = collaborationrun.ErrExecutionUnverifiable, 1
			}
			ref, err := registeredCoordinatorTurn(root, parent)
			if err != nil {
				t.Fatal(err)
			}
			before, err := a.repo.GetContinuation(t.Context(), continuationID)
			if err != nil {
				t.Fatal(err)
			}
			if err = a.cancelUnacceptedNativeCoordinator(t.Context(), root, parent, ref); !errors.Is(err, want) {
				t.Fatalf("cancellation refusal=%v want=%v", err, want)
			}
			current, rootErr := a.repo.GetRoot(t.Context(), root.ID)
			activation, parentErr := a.repo.Coordinator(t.Context(), root.ID)
			after, continuationErr := a.repo.GetContinuation(t.Context(), continuationID)
			if rootErr != nil || parentErr != nil || continuationErr != nil || current.State != collaborationrun.RootCancelling || activation.State != "dispatching" || after.State != before.State || after.Fence != before.Fence || port.revocations != wantRevocations {
				t.Fatalf("unproven stop released obligation: root=%+v activation=%+v continuation=%+v revocations=%d errors=%v/%v/%v", current, activation, after, port.revocations, rootErr, parentErr, continuationErr)
			}
		})
	}
}
