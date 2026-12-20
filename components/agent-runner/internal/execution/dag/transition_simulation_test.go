package dagrun

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"testing"
)

func TestRecoveryTransitionSimulationPreservesInvariants(t *testing.T) {
	t.Parallel()

	for seed := uint64(1); seed <= 80; seed++ {
		rng := rand.New(rand.NewPCG(seed, seed^0x517cc1b727220a95))

		flow := Flow{
			WorkNodes: []Stage{
				{ID: "plan", Title: "Plan", Outputs: []string{"plan.md"}},
				{ID: "code", Title: "Code", DependsOn: []string{"plan"}, Inputs: []string{"plan.md"}, Outputs: []string{"diff.patch"}},
				{ID: "lint", Title: "Lint", DependsOn: []string{"plan"}, Inputs: []string{"plan.md"}, Outputs: []string{"lint.txt"}},
				{ID: "gate", Title: "Gate", DependsOn: []string{"code", "lint"}, Inputs: []string{"diff.patch", "lint.txt"}, Outputs: []string{"gate.json"}},
			},
			Recovery: RecoveryPolicy{
				MaxAttemptsPerStage: 6,
				MaxReworksPerTarget: 4,
				MaxTotalReworks:     6,
			},
		}

		snap := Snapshot{
			TaskID:              "sim-task",
			ExecutionGeneration: 1,
			Status:              TaskRunning,
			WorkNodes: []StageSnapshot{
				{ID: "plan", Title: "Plan", Status: StageCompleted, Attempt: 1, Generation: 1, Outputs: []string{"plan.md"}},
				{ID: "code", Title: "Code", DependsOn: []string{"plan"}, Inputs: []string{"plan.md"}, Outputs: []string{"diff.patch"}, Status: StageCompleted, Attempt: 1, Generation: 1},
				{ID: "lint", Title: "Lint", DependsOn: []string{"plan"}, Inputs: []string{"plan.md"}, Outputs: []string{"lint.txt"}, Status: StageCompleted, Attempt: 1, Generation: 1},
				{ID: "gate", Title: "Gate", DependsOn: []string{"code", "lint"}, Inputs: []string{"diff.patch", "lint.txt"}, Outputs: []string{"gate.json"}, Status: StageCompleted, Attempt: 1, Generation: 1},
			},
		}

		targets := []string{"plan", "code", "lint", "gate"}
		kinds := []string{"semantic_rework", "approval_request_changes", "manual_resume"}
		totalAppliedReworks := 0

		for step := range 12 {
			target := targets[rng.IntN(len(targets))]
			kind := kinds[rng.IntN(len(kinds))]
			reqID := fmt.Sprintf("cmd-%d-%d", seed, step)
			if len(snap.RecoveryJournal) > 0 && rng.IntN(4) == 0 {
				// Inject idempotent replay of an already-applied command ID.
				reqID = snap.RecoveryJournal[rng.IntN(len(snap.RecoveryJournal))].ID
			}
			req := transitionRequest{
				ID:               reqID,
				Kind:             kind,
				SourceWorkNodeID: "gate",
				SourceAttempt:    1,
				TargetWorkNodeID: target,
				Reason:           "simulated recovery",
			}
			snap = stepRecoverySimulation(t, flow, snap, req, seed, step, &totalAppliedReworks)
		}
	}
}

func stepRecoverySimulation(t *testing.T, flow Flow, snap Snapshot, req transitionRequest, seed uint64, step int, totalAppliedReworks *int) Snapshot {
	t.Helper()
	prevGen := snap.ExecutionGeneration
	prevSnap := snap.Clone()
	next, changed, err := applyTransition(flow, snap, req)

	if containsJournalID(prevSnap.RecoveryJournal, req.ID) {
		if err != nil || changed || !reflect.DeepEqual(next.WorkNodes, prevSnap.WorkNodes) {
			t.Fatalf("seed=%d step=%d idempotent replay mutated state: changed=%v err=%v", seed, step, changed, err)
		}
		return snap
	}
	if err != nil {
		return snap
	}
	if !changed {
		t.Fatalf("seed=%d step=%d new transition returned changed=false without error", seed, step)
	}
	if next.ExecutionGeneration != prevGen+1 {
		t.Fatalf("seed=%d step=%d gen=%d want %d", seed, step, next.ExecutionGeneration, prevGen+1)
	}
	if req.Kind != "manual_resume" {
		*totalAppliedReworks++
		if flow.Recovery.MaxTotalReworks > 0 && *totalAppliedReworks > flow.Recovery.MaxTotalReworks {
			t.Fatalf("seed=%d exceeded MaxTotalReworks (%d > %d)", seed, *totalAppliedReworks, flow.Recovery.MaxTotalReworks)
		}
	}

	assertStagesReset(t, flow, prevSnap, next, req.TargetWorkNodeID, seed)
	for i := range next.WorkNodes {
		next.WorkNodes[i].Status = StageCompleted
	}
	return next
}

func assertStagesReset(t *testing.T, flow Flow, prevSnap, next Snapshot, target string, seed uint64) {
	t.Helper()
	expectedReset := transitiveDependents(flow.WorkNodes, target)
	for i := range next.WorkNodes {
		st := next.WorkNodes[i]
		if _, ok := expectedReset[st.ID]; ok {
			if st.Status != StagePending || st.Generation != next.ExecutionGeneration {
				t.Fatalf("seed=%d stage=%s not reset properly: %+v", seed, st.ID, st)
			}
			continue
		}
		if !reflect.DeepEqual(st, prevSnap.WorkNodes[i]) {
			t.Fatalf("seed=%d unrelated stage %s mutated", seed, st.ID)
		}
	}
}

func containsJournalID(journal []RecoveryTransition, id string) bool {
	for _, r := range journal {
		if r.ID == id {
			return true
		}
	}
	return false
}

func transitiveDependents(stages []Stage, root string) map[string]struct{} {
	children := make(map[string][]string, len(stages))
	for _, st := range stages {
		for _, dep := range st.DependsOn {
			children[dep] = append(children[dep], st.ID)
		}
	}
	out := map[string]struct{}{root: {}}
	queue := []string{root}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, ch := range children[cur] {
			if _, seen := out[ch]; !seen {
				out[ch] = struct{}{}
				queue = append(queue, ch)
			}
		}
	}
	return out
}
