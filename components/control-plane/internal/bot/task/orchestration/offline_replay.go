package remotetask

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runtimesnapshot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/snapshot"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

const maxOfflineArchiveEvents = 100_000

func (m *Manager) currentTime() time.Time {
	if m.now != nil {
		return m.now().UTC()
	}
	return time.Now().UTC()
}

func (m *Manager) lookupRecord(workspaceID, taskID string) (persistedRecord, bool) {
	m.mu.RLock()
	record, exists := m.records[taskID]
	m.mu.RUnlock()
	if !exists || workspaceID != "" && record.WorkspaceID != workspaceID {
		return persistedRecord{}, false
	}
	return record, true
}

func (m *Manager) isInProcessRunnerRecord(record persistedRecord) bool {
	if retiredLocalRecord(record) || m.usesInProcessRunner == nil {
		return false
	}
	access, err := runnerAccess(record.Sandbox.RunnerAccess, record.Sandbox.Endpoint)
	if err != nil {
		return false
	}
	return m.usesInProcessRunner(record.Sandbox, access)
}

func (m *Manager) openInProcessHistoryRunner(record persistedRecord) runnerport.Client {
	if retiredLocalRecord(record) || m.usesInProcessRunner == nil || m.dialRunnerAccess == nil {
		return nil
	}
	access, err := runnerAccess(record.Sandbox.RunnerAccess, record.Sandbox.Endpoint)
	if err != nil || !m.usesInProcessRunner(record.Sandbox, access) {
		return nil
	}
	runner, err := m.dialRunnerAccess(access, m.runnerToken(record.SandboxID))
	if err != nil {
		return nil
	}
	return runner
}

func (m *Manager) eventContentRunner(route *route, workspaceID, taskID string) (runnerport.Client, bool) {
	route.mu.RLock()
	runner := route.runner
	route.mu.RUnlock()
	if runner != nil {
		return runner, false
	}
	if record, ok := m.lookupRecord(workspaceID, taskID); ok {
		if offline := m.openInProcessHistoryRunner(record); offline != nil {
			return offline, true
		}
	}
	return nil, false
}

func (m *Manager) recoverInProcessSnapshot(ctx context.Context, record persistedRecord) (TaskSnapshot, bool) {
	runner := m.openInProcessHistoryRunner(record)
	if runner == nil {
		return TaskSnapshot{}, false
	}
	defer closeRunner(runner)
	execution, err := readActiveTaskExecution(ctx, runner, record)
	if err != nil {
		return TaskSnapshot{}, false
	}
	snapshot := hydrateRunnerSnapshot(initialSnapshot(record), executionSnapshot(execution))
	snapshot.RuntimeAvailable = false
	if snapshot.MergeRequest == nil && record.ListSnapshot != nil && record.ListSnapshot.MergeRequest != nil {
		mr := *record.ListSnapshot.MergeRequest
		snapshot.MergeRequest = &mr
	}
	return snapshot, true
}

func (m *Manager) openOfflineWatch(ctx context.Context, workspaceID, taskID string, afterSeq uint64) (runnerport.Client, runnerport.Subscription, bool) {
	record, exists := m.lookupRecord(workspaceID, taskID)
	if !exists {
		return nil, runnerport.Subscription{}, false
	}
	runner := m.openInProcessHistoryRunner(record)
	if runner == nil {
		return nil, runnerport.Subscription{}, false
	}
	sub, err := runner.WatchExecution(ctx, runnerport.WatchExecutionRequest{
		ExecutionScope: runnerport.ExecutionScope{WorkspaceID: workspaceID, TaskID: taskID},
		AfterSequence:  afterSeq,
	})
	if err != nil {
		closeRunner(runner)
		return nil, runnerport.Subscription{}, false
	}
	return runner, sub, true
}

func (m *Manager) subscribeOffline(ctx context.Context, workspaceID, taskID string, snapshot TaskSnapshot, afterSeq uint64) (TaskSubscription, error) {
	runner, sub, ok := m.openOfflineWatch(ctx, workspaceID, taskID, afterSeq)
	if !ok {
		return offlineTerminalSubscription(taskID, snapshot, afterSeq, m.currentTime()), nil
	}
	events := make(chan TaskEvent, 256)
	go safego.Run("offline-replay-forward", func() { m.forwardOfflineEvents(ctx, runner, sub.Events, taskID, snapshot, afterSeq, events) })
	return TaskSubscription{ID: "offline:" + sub.ID, Events: events}, nil
}

func (m *Manager) forwardOfflineEvents(
	ctx context.Context,
	runner runnerport.Client,
	upstream <-chan runnerport.Event,
	taskID string,
	snapshot TaskSnapshot,
	afterSeq uint64,
	out chan<- TaskEvent,
) {
	defer close(out)
	defer closeRunner(runner)
	lastSeq := afterSeq
	emittedTerminal := false
	for incoming := range upstream {
		ev, isTerminal := m.decorateOfflineEvent(taskID, incoming, snapshot)
		lastSeq = max(lastSeq, ev.Seq)
		emittedTerminal = emittedTerminal || isTerminal
		if !sendTaskEvent(ctx, out, ev) {
			return
		}
	}
	if !emittedTerminal {
		sendTaskEvent(ctx, out, offlineTerminalEvent(taskID, snapshot, lastSeq+1, m.currentTime()))
	}
}

func (m *Manager) decorateOfflineEvent(taskID string, incoming runnerport.Event, terminalSnapshot TaskSnapshot) (TaskEvent, bool) {
	ev := m.hydrateRunnerEvent(taskID, taskEvent(incoming))
	isTerminal := isTerminalTaskEvent(ev.Type)
	if ev.Snapshot == nil {
		return ev, isTerminal
	}
	snap := ev.Snapshot.Clone()
	if isTerminal {
		snap = terminalSnapshot.Clone()
	}
	snap.RuntimeAvailable = false
	ev.Snapshot = &snap
	return ev, isTerminal
}

func isTerminalTaskEvent(eventType string) bool {
	return eventType == "task.completed" || eventType == "task.failed" || eventType == "task.canceled"
}

func sendTaskEvent(ctx context.Context, out chan<- TaskEvent, ev TaskEvent) bool {
	select {
	case out <- ev:
		return true
	case <-ctx.Done():
		return false
	}
}

func offlineTerminalSubscription(taskID string, snapshot TaskSnapshot, afterSeq uint64, at time.Time) TaskSubscription {
	prefix := "lost:"
	if snapshot.Status == TaskCompleted || snapshot.Status == TaskCanceled {
		prefix = "archived:"
	}
	return TaskSubscription{
		ID:      prefix + taskID,
		Backlog: []TaskEvent{offlineTerminalEvent(taskID, snapshot, afterSeq+1, at)},
		Events:  closedEvents(),
	}
}

func offlineTerminalEvent(taskID string, snapshot TaskSnapshot, seq uint64, at time.Time) TaskEvent {
	eventType := "task.failed"
	if snapshot.Status == TaskCompleted {
		eventType = "task.completed"
	}
	snap := snapshot.Clone()
	snap.RuntimeAvailable = false
	return TaskEvent{Seq: seq, TaskID: taskID, Type: eventType, Snapshot: &snap, At: at}
}

func (m *Manager) inProcessConversationArchive(ctx context.Context, workspaceID, taskID string, record persistedRecord) (taskcontract.ConversationArchiveView, bool, error) {
	runner := m.openInProcessHistoryRunner(record)
	if runner == nil {
		return taskcontract.ConversationArchiveView{}, false, nil
	}
	defer closeRunner(runner)

	execution, err := runner.GetExecution(ctx, runnerport.ExecutionScope{WorkspaceID: workspaceID, TaskID: taskID})
	if err != nil {
		return taskcontract.ConversationArchiveView{}, true, mapRunnerPortError(err)
	}
	if !isTerminalExecutionStatus(execution.Status) {
		return taskcontract.ConversationArchiveView{Status: "not_started"}, true, nil
	}
	events, lastSeq, err := m.collectInProcessArchiveEvents(ctx, runner, workspaceID, taskID)
	if err != nil {
		return taskcontract.ConversationArchiveView{}, true, err
	}
	generation := max(record.ActiveExecutionGeneration, 1)
	document := taskcontract.ConversationArchive{
		Version:             1,
		ContentVersion:      1,
		TaskID:              taskID,
		WorkspaceID:         workspaceID,
		ExecutionGeneration: generation,
		ExportedAt:          m.currentTime(),
		ThroughSequence:     lastSeq,
		Complete:            true,
		Messages:            archiveFormalMessages(taskID, events),
	}
	encoded, err := json.Marshal(document)
	if err != nil {
		return taskcontract.ConversationArchiveView{}, true, err
	}
	return taskcontract.ConversationArchiveView{
		Status:     "ready",
		SnapshotID: fmt.Sprintf("transcript-%s-g%d", taskID, generation),
		SHA256:     runtimesnapshot.SHA256(encoded),
		Document:   &document,
	}, true, nil
}

func (m *Manager) collectInProcessArchiveEvents(ctx context.Context, runner runnerport.Client, workspaceID, taskID string) ([]TaskEvent, uint64, error) {
	watchCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	sub, err := runner.WatchExecution(watchCtx, runnerport.WatchExecutionRequest{
		ExecutionScope: runnerport.ExecutionScope{WorkspaceID: workspaceID, TaskID: taskID},
	})
	if err != nil {
		return nil, 0, mapRunnerPortError(err)
	}
	events := make([]TaskEvent, 0, 64)
	var lastSeq uint64
	for incoming := range sub.Events {
		ev := m.hydrateRunnerEvent(taskID, taskEvent(incoming))
		if ev.Seq > lastSeq {
			lastSeq = ev.Seq
		}
		if len(events) < maxOfflineArchiveEvents {
			events = append(events, ev)
		}
	}
	if watchCtx.Err() != nil {
		return nil, 0, watchCtx.Err()
	}
	return events, lastSeq, nil
}

func isTerminalExecutionStatus(status runnerport.ExecutionStatus) bool {
	return status == runnerport.ExecutionCompleted ||
		status == runnerport.ExecutionFailed ||
		status == runnerport.ExecutionCanceled
}
