package workspaceagent_test

import (
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectWorkbenchDispatchCycleClipsQueueAndDependencyWait(t *testing.T) {
	base := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	at := func(minutes int) time.Time { return base.Add(time.Duration(minutes) * time.Minute) }
	from, to, observed := at(2), at(12), at(20)
	cycle := api.ProjectCycleMetrics{}
	for _, step := range []struct {
		phase      string
		start, end time.Time
	}{
		{"pending_capacity", at(0), at(4)},
		{"blocked", at(4), at(7)},
		{"preparing_thread", at(7), at(10)},
		{"thread_ready", at(10), at(13)},
		{"accepted", at(13), at(20)},
	} {
		source := api.ProjectSourceEvent{Type: "dispatch." + step.phase, OccurredAt: step.start}
		workspaceagent.AddWorkbenchCycleEvent(&cycle, source, &step.end, &from, &to, observed)
	}
	workspaceagent.FinishWorkbenchCycle(&cycle)
	if cycle.Queued.Milliseconds != 7*time.Minute.Milliseconds() || cycle.Blocked.Milliseconds != 3*time.Minute.Milliseconds() || cycle.Queued.Status != "complete" {
		t.Fatalf("clipped cycle=%+v", cycle)
	}
	oldStart, oldEnd := at(-10), at(-5)
	workspaceagent.AddWorkbenchDuration(&cycle.Queued, &oldStart, &oldEnd, &from, &to, observed)
	if cycle.Queued.UnknownIntervals != 0 || cycle.Queued.Milliseconds != 7*time.Minute.Milliseconds() {
		t.Fatalf("outside-window interval changed totals=%+v", cycle.Queued)
	}
	cycle = api.ProjectCycleMetrics{}
	start := at(16)
	workspaceagent.AddWorkbenchCycleEvent(&cycle, api.ProjectSourceEvent{Type: "dispatch.pending_capacity", OccurredAt: start}, nil, nil, nil, observed)
	workspaceagent.FinishWorkbenchCycle(&cycle)
	if cycle.Queued.Milliseconds != 0 || len(cycle.Queued.OpenSince) != 1 || !cycle.Queued.OpenSince[0].Equal(start) || cycle.Queued.Status != "open" {
		t.Fatalf("open preacceptance queue=%+v", cycle.Queued)
	}
}

func TestProjectWorkbenchDispatchCycleMarksMissingHistoryUnknown(t *testing.T) {
	target := testWorkbenchTarget("ws", "user")
	record := dispatchTestRecord("legacy")
	record.Operation.Revision = 3
	cycle := api.ProjectCycleMetrics{}
	workspaceagent.MarkMissingWorkbenchCycleHistory(&cycle, []workspaceagent.DispatchRecordForTest{record}, map[string]uint64{record.Operation.ID: 3}, target, nil, nil)
	workspaceagent.FinishWorkbenchCycle(&cycle)
	if cycle.Queued.UnknownIntervals != 1 || cycle.Queued.Status != "partial" {
		t.Fatalf("legacy queue invented as measured: %+v", cycle.Queued)
	}
}

func TestProjectWorkbenchPendingCapacityAddsOnlyPreacceptedIntents(t *testing.T) {
	capacity := api.ProjectCapacity{Known: true, Limit: 1, Busy: 1, Available: 0}
	items := []api.ProjectWorkItem{
		{ID: "one", OperationRevision: 1, Phase: "pending_capacity"},
		{ID: "two", OperationRevision: 1, Phase: "preparing_thread"},
	}
	workspaceagent.MergeWorkbenchPendingCapacity(&capacity, items, nil)
	if capacity.ProjectQueued != 2 || capacity.Busy != 1 || capacity.Available != 0 {
		t.Fatalf("two preaccepted intentions=%+v", capacity)
	}
	capacity.ProjectQueued = 1 // Runner 已数到当前线程的 queued Turn。
	items = []api.ProjectWorkItem{{ID: "one", ThreadID: "thread", OperationRevision: 1, Phase: "submitting"}}
	threads := []api.Thread{{ID: "thread", WorkItemID: "one", OperationRevision: 1, LastTurnStatus: "queued"}}
	workspaceagent.MergeWorkbenchPendingCapacity(&capacity, items, threads)
	if capacity.ProjectQueued != 1 {
		t.Fatalf("Runner queued Turn double-counted: %+v", capacity)
	}
}
