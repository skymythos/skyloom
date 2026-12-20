package remotetask

import (
	"context"
	"errors"
	"math/rand/v2"
	"testing"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
)

func TestOrchestrationApprovalSimulationInvariants(t *testing.T) {
	t.Parallel()

	decisions := []runnerport.ApprovalDecision{
		runnerport.ApprovalRequestChanges,
		runnerport.ApprovalTimeout,
	}
	lookupStates := []runnerport.CommandResultStatus{
		runnerport.CommandResultNotFound,
		runnerport.CommandResultInProgress,
		runnerport.CommandResultOutcomeUnknown,
		runnerport.CommandResultConflict,
	}

	for seed := uint64(1); seed <= 60; seed++ {
		rng := rand.New(rand.NewPCG(seed, seed^0xa5a5a5a55a5a5a5a))
		gen := uint64(5 + rng.IntN(10))
		dec := decisions[rng.IntN(len(decisions))]

		input, manager, runner, repo := approvalResultFixture(t, gen, dec)
		// Force intermittent repository save failure before eventual recovery.
		repo.saveErr = errors.New("transient store failure")
		got, err := manager.DecideCompletionApprovalWithResult(t.Context(), input)
		if !errors.Is(err, repo.saveErr) || got.ExecutionGeneration != gen {
			t.Fatalf("seed=%d unexpected save failure behavior: got=%+v err=%v", seed, got, err)
		}
		if runner.applyCalls != 1 {
			t.Fatalf("seed=%d expected exactly 1 ApplyCommand call, got %d", seed, runner.applyCalls)
		}
		repo.saveErr = nil

		// Random sequence of unsafe unknown lookups must never increment applyCalls or advance generation prematurely.
		for range 4 {
			st := lookupStates[rng.IntN(len(lookupStates))]
			runner.lookup = runnerport.CommandResult{Status: st}
			res, err := manager.ReconcileCompletionApproval(t.Context(), input)
			if err != nil || res.Status != st || runner.applyCalls != 1 {
				t.Fatalf("seed=%d unsafe reconcile during %v: res=%+v err=%v calls=%d", seed, st, res, err, runner.applyCalls)
			}
		}

		// Recovery completes cleanly once runner reports Completed without replaying ApplyCommand.
		runner.lookup = runnerport.CommandResult{
			Status:    runnerport.CommandResultCompleted,
			Execution: &runner.result,
		}
		recovered, err := manager.ReconcileCompletionApproval(t.Context(), input)
		if err != nil || recovered.Status != runnerport.CommandResultCompleted || runner.applyCalls != 1 {
			t.Fatalf("seed=%d reconcile failed: res=%+v err=%v calls=%d", seed, recovered, err, runner.applyCalls)
		}
		if manager.records["task"].ActiveExecutionGeneration != int(gen) {
			t.Fatalf("seed=%d generation=%d want %d", seed, manager.records["task"].ActiveExecutionGeneration, gen)
		}

		// Re-running reconciliation or failing authorization must never replay ApplyCommand.
		authErr := errors.New("authorization revoked")
		staleInput := input
		staleInput.IdempotencyKey = "reauth-key"
		staleInput.ExpectedExecutionGeneration = gen - 1
		if _, err := manager.DecideCompletionApprovalAuthorized(t.Context(), staleInput, func(context.Context) error { return authErr }); !errors.Is(err, authErr) || runner.applyCalls != 1 {
			t.Fatalf("seed=%d denied authorization replayed command: err=%v calls=%d", seed, err, runner.applyCalls)
		}
	}
}
