package remotetask

import (
	"context"
	"errors"
	"time"

	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotpersonal"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

func (m *Manager) runPersonalTask(parent context.Context, record persistedRecord) {
	ctx, cancel := context.WithDeadline(parent, record.PersonalDeadline)
	defer cancel()
	done := make(chan struct{})
	defer close(done)
	go safego.Run("personal-task-cancel-watch", func() { m.watchPersonalCancellation(ctx, cancel, done, record.TaskID) })
	selection := record.ListSnapshot.PersonalSubscription
	reply, err := m.personalExecutor.Run(ctx, record.Request.CreatedByUserID, skybotpersonal.Inference{WorkspaceID: record.WorkspaceID, IdempotencyKey: record.TaskID, Usage: "skybot-task", Runtime: selection.RuntimeID, Model: selection.Model, Prompt: selection.Prompt})
	status, message := TaskCompleted, ""
	if err != nil {
		status, message = TaskFailed, err.Error()
	}
	// Cleanup may run after process shutdown cancellation, so use a bounded detached context.
	saveCtx, saveCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer saveCancel()
	_ = m.finishPersonalTask(saveCtx, record.TaskID, status, reply, message)
}

func (m *Manager) watchPersonalCancellation(ctx context.Context, cancel context.CancelFunc, done <-chan struct{}, id string) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-m.ctx.Done():
			cancel()
			return
		case <-ticker.C:
			record, err := m.repository.Get(ctx, id)
			if err != nil || record.FinalSnapshot != nil {
				cancel()
				return
			}
		}
	}
}

func (m *Manager) finishPersonalTask(ctx context.Context, id string, status TaskStatus, reply, message string) error {
	record, err := m.repository.Get(ctx, id)
	if err != nil {
		return err
	}
	if record.FinalSnapshot != nil {
		return nil
	}
	snapshot := personalTaskCompletionSnapshot(record, status, reply, message)
	record.FinalSnapshot = &snapshot
	record.ListSnapshot = &snapshot
	now := m.now().UTC()
	record.TerminalAt = &now
	saved, err := m.repository.Save(ctx, record, record.Revision)
	if err == nil {
		m.cacheCreationRecord(saved)
	}
	return err
}

func personalTaskCompletionSnapshot(record persistedRecord, status TaskStatus, reply, message string) TaskSnapshot {
	snapshot := record.ListSnapshot.Clone()
	personal := *snapshot.PersonalSubscription
	personal.Result, personal.Error = reply, message
	snapshot.PersonalSubscription = &personal
	snapshot.Status = status
	return snapshot
}

const personalTaskExpired = "Personal Runner task expired; execution is not replayed."

func (m *Manager) readPersonalSnapshot(record persistedRecord) TaskSnapshot {
	if record.FinalSnapshot == nil && !m.now().Before(record.PersonalDeadline) {
		return personalTaskCompletionSnapshot(record, TaskFailed, "", personalTaskExpired)
	}
	return cachedTaskSnapshot(record)
}

func (m *Manager) personalSnapshot(ctx context.Context, record persistedRecord) (TaskSnapshot, error) {
	if record.FinalSnapshot == nil && !m.now().Before(record.PersonalDeadline) {
		if err := m.finishPersonalTask(ctx, record.TaskID, TaskFailed, "", personalTaskExpired); err != nil && !errors.Is(err, errRecordConflict) {
			return TaskSnapshot{}, err
		}
		var err error
		record, err = m.repository.Get(ctx, record.TaskID)
		if err != nil {
			return TaskSnapshot{}, err
		}
	}
	return cachedTaskSnapshot(record), nil
}

func (m *Manager) cancelPersonalTask(ctx context.Context, record persistedRecord, workspaceID, userID string) error {
	if record.WorkspaceID != workspaceID || !personalTaskOwner(ctx, record) {
		return ErrTaskNotFound
	}
	if record.Request.CreatedByUserID != userID {
		return taskpolicy.ErrForbidden
	}
	return m.finishPersonalTask(ctx, record.TaskID, TaskCanceled, "", "Canceled by owner.")
}

func (m *Manager) subscribePersonal(ctx context.Context, record persistedRecord, workspaceID string, afterSeq uint64) (TaskSubscription, error) {
	if record.WorkspaceID != workspaceID || !personalTaskOwner(ctx, record) {
		return TaskSubscription{}, ErrTaskNotFound
	}
	events := make(chan TaskEvent, 1)
	go safego.Run("personal-task-poll-events", func() { m.pollPersonalEvents(ctx, record.TaskID, afterSeq, events) })
	return TaskSubscription{ID: "personal:" + record.TaskID, Events: events}, nil
}

func (m *Manager) pollPersonalEvents(ctx context.Context, id string, after uint64, events chan<- TaskEvent) {
	defer close(events)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		event, terminal, err := m.personalEvent(ctx, id)
		if err != nil {
			return
		}
		if event.Seq > after {
			select {
			case events <- event:
				after = event.Seq
			case <-ctx.Done():
				return
			}
		}
		if terminal {
			return
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return
		case <-m.ctx.Done():
			return
		}
	}
}

func personalTaskOwner(ctx context.Context, record persistedRecord) bool {
	p, ok := iam.PrincipalFromContext(ctx)
	return ok && !p.IsService() && p.SubjectID == record.Request.CreatedByUserID && p.CanAccessWorkspace(record.WorkspaceID)
}

func (m *Manager) personalEvent(ctx context.Context, id string) (TaskEvent, bool, error) {
	record, err := m.repository.Get(ctx, id)
	if err != nil {
		return TaskEvent{}, false, err
	}
	if _, err = m.personalSnapshot(ctx, record); err != nil {
		return TaskEvent{}, false, err
	}
	current, err := m.repository.Get(ctx, id)
	if err != nil {
		return TaskEvent{}, false, err
	}
	snapshot := cachedTaskSnapshot(current)
	return TaskEvent{Seq: current.Revision, TaskID: id, Type: "task." + string(snapshot.Status), Snapshot: &snapshot, At: m.now().UTC()}, snapshot.Status != TaskRunning, nil
}
