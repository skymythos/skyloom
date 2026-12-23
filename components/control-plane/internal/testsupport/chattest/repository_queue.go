package chattest

import (
	"context"
	"sort"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

func cancelableTurnOwned(turn workspaceagent.Turn, exists bool, userID, workspaceID, conversationID string) error {
	if !exists || turn.UserID != userID || turn.WorkspaceID != workspaceID || turn.ConversationID != conversationID {
		return workspaceagent.ErrNotFound
	}
	return nil
}

func (r *MemoryRepository) Cancel(_ context.Context, userID, workspaceID, conversationID, turnID string, expectedRevision uint64, now time.Time) (workspaceagent.Turn, workspaceagent.Event, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	turn, exists := r.Turns[turnID]
	if err := cancelableTurnOwned(turn, exists, userID, workspaceID, conversationID); err != nil {
		return workspaceagent.Turn{}, workspaceagent.Event{}, err
	}
	if expectedRevision == 0 || turn.Revision != expectedRevision || turn.Status != workspaceagent.TurnQueued && turn.Status != workspaceagent.TurnRunning {
		return workspaceagent.Turn{}, workspaceagent.Event{}, workspaceagent.ErrConflict
	}
	runID, job, ok := r.findJobByTurnLocked(turnID)
	if !ok {
		return workspaceagent.Turn{}, workspaceagent.Event{}, workspaceagent.ErrNotFound
	}
	turn.Status, turn.Revision, turn.NextEventSequence, turn.UpdatedAt, turn.CompletedAt = workspaceagent.TurnCanceled, turn.Revision+1, turn.NextEventSequence+1, now, &now
	job.State, job.UpdatedAt, job.CompletedAt = workspaceagent.JobCanceled, now, &now
	clearLease(&job)
	state := r.QueueStates[conversationID]
	if state.EditingTurnID == turnID {
		state.EditingTurnID = ""
		state.Revision++
		r.QueueStates[conversationID] = state
	}
	r.Turns[turnID], r.Jobs[runID] = turn, job
	event := r.AssignCursorLocked(workspaceagent.Event{TurnID: turnID, Sequence: turn.NextEventSequence, Type: workspaceagent.EventTurnCanceled, Data: []byte(`{"status":"canceled"}`), OccurredAt: now})
	r.Events[turnID] = append(r.Events[turnID], event)
	r.PublishLocked(event)
	return turn, event, nil
}

func (r *MemoryRepository) findJobByTurnLocked(turnID string) (string, workspaceagent.Job, bool) {
	for candidateID, candidate := range r.Jobs {
		if candidate.TurnID == turnID {
			return candidateID, candidate, true
		}
	}
	return "", workspaceagent.Job{}, false
}

func (r *MemoryRepository) LeaseActive(_ context.Context, lease workspaceagent.Lease) (bool, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	job, exists := r.Jobs[lease.Job.RunID]
	if !exists {
		return false, nil
	}
	turn := r.Turns[job.TurnID]
	return job.State == workspaceagent.JobLeased && job.LeaseToken == lease.Job.LeaseToken && (turn.Status == workspaceagent.TurnQueued || turn.Status == workspaceagent.TurnRunning), nil
}

func (r *MemoryRepository) streamMemoryEvents(ctx context.Context, id string, subscriber *memoryEventSubscriber, afterCursor uint64, destination chan<- workspaceagent.Event) {
	defer close(destination)
	defer func() {
		r.Mu.Lock()
		delete(r.subscribers, id)
		r.Mu.Unlock()
	}()

	cursor := afterCursor
	for {
		r.Mu.Lock()
		pending := r.eventsAfterCursorLocked(subscriber.conversationID, cursor)
		r.Mu.Unlock()
		for _, event := range pending {
			select {
			case destination <- event:
				cursor = event.Cursor
			case <-ctx.Done():
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-subscriber.signal:
		}
	}
}

func (r *MemoryRepository) eventsAfterCursorLocked(conversationID string, afterCursor uint64) []workspaceagent.Event {
	values := []workspaceagent.Event{}
	for turnID, turn := range r.Turns {
		if turn.ConversationID != conversationID {
			continue
		}
		for _, event := range r.Events[turnID] {
			if event.Cursor > afterCursor {
				values = append(values, cloneEvent(event))
			}
		}
	}
	sort.Slice(values, func(i, j int) bool { return values[i].Cursor < values[j].Cursor })
	return values
}

func (r *MemoryRepository) AssignCursorLocked(event workspaceagent.Event) workspaceagent.Event {
	r.nextEventCursor++
	event.Cursor = r.nextEventCursor
	return cloneEvent(event)
}

func (r *MemoryRepository) PublishLocked(event workspaceagent.Event) {
	turn, exists := r.Turns[event.TurnID]
	if !exists {
		return
	}
	for _, subscriber := range r.subscribers {
		if subscriber.userID != turn.UserID || subscriber.workspaceID != turn.WorkspaceID || subscriber.conversationID != turn.ConversationID {
			continue
		}
		select {
		case subscriber.signal <- struct{}{}:
		default:
		}
	}
}

func (r *MemoryRepository) Claim(_ context.Context, request workspaceagent.ClaimRequest) (workspaceagent.Lease, error) {
	if request.WorkerID == "" || !workspaceagent.ValidLeaseTTL(request.LeaseTTL) {
		return workspaceagent.Lease{}, workspaceagent.ErrInvalid
	}
	r.Mu.Lock()
	defer r.Mu.Unlock()
	now := time.Now().UTC()
	Jobs := r.claimableJobsLocked(now)
	if len(Jobs) == 0 {
		return workspaceagent.Lease{}, workspaceagent.ErrJobUnavailable
	}
	job := Jobs[0]
	until := now.Add(request.LeaseTTL)
	leaseToken, err := workspaceagent.Token()
	if err != nil {
		return workspaceagent.Lease{}, err
	}
	job.State, job.Attempts, job.LeaseOwner, job.LeaseToken, job.LeaseUntil, job.UpdatedAt = workspaceagent.JobLeased, job.Attempts+1, request.WorkerID, leaseToken, &until, now
	r.Jobs[job.RunID] = job
	r.markMessageDeliveredLocked(r.Turns[job.TurnID].MessageID, now)
	return workspaceagent.Lease{Turn: CloneTurn(r.Turns[job.TurnID]), Job: cloneJob(job)}, nil
}

func (r *MemoryRepository) jobClaimableLocked(job workspaceagent.Job, now time.Time) bool {
	turn := r.Turns[job.TurnID]
	state := r.QueueStates[turn.ConversationID]
	if state.Paused || state.EditingTurnID != "" {
		return false
	}
	if !r.isConversationQueueHeadLocked(job, turn.ConversationID) || r.hasLiveConversationLeaseLocked(turn.ConversationID, job.RunID, now) {
		return false
	}
	if job.State == workspaceagent.JobQueued && !job.AvailableAt.After(now) {
		return true
	}
	return job.State == workspaceagent.JobLeased && job.LeaseUntil != nil && !job.LeaseUntil.After(now)
}

func (r *MemoryRepository) claimableJobsLocked(now time.Time) []workspaceagent.Job {
	Jobs := make([]workspaceagent.Job, 0, len(r.Jobs))
	for _, job := range r.Jobs {
		if r.jobClaimableLocked(job, now) {
			Jobs = append(Jobs, job)
		}
	}
	sort.Slice(Jobs, func(i, j int) bool {
		a, b := r.Turns[Jobs[i].TurnID], r.Turns[Jobs[j].TurnID]
		if a.QueuePriority != b.QueuePriority {
			return a.QueuePriority > b.QueuePriority
		}
		return r.queueSequences[Jobs[i].RunID] < r.queueSequences[Jobs[j].RunID]
	})
	return Jobs
}

func (r *MemoryRepository) markMessageDeliveredLocked(messageID string, now time.Time) {
	message := r.Messages[messageID]
	if message.DeliveredAt != nil {
		return
	}
	deliveredAt := r.nextConversationDeliveredAtLocked(message.ConversationID, now)
	message.DeliveredAt = &deliveredAt
	if ord := workspaceagent.PGMessageCursor(message).Ordinal; ord > 0 {
		message.Ordinal = ord
	}
	r.Messages[message.ID] = message
}

func (r *MemoryRepository) nextConversationDeliveredAtLocked(conversationID string, candidate time.Time) time.Time {
	var maxExisting time.Time
	for _, msg := range r.Messages {
		if msg.ConversationID == conversationID && msg.DeliveredAt != nil && msg.DeliveredAt.After(maxExisting) {
			maxExisting = *msg.DeliveredAt
		}
	}
	return workspaceagent.NextMonotonicDeliveredAt(maxExisting, candidate)
}

func (r *MemoryRepository) isConversationQueueHeadLocked(candidate workspaceagent.Job, conversationID string) bool {
	sequence := r.queueSequences[candidate.RunID]
	for runID, job := range r.Jobs {
		if runID == candidate.RunID || r.Turns[job.TurnID].ConversationID != conversationID || job.State != workspaceagent.JobQueued && job.State != workspaceagent.JobLeased {
			continue
		}
		candidateTurn, otherTurn := r.Turns[candidate.TurnID], r.Turns[job.TurnID]
		if otherTurn.QueuePriority > candidateTurn.QueuePriority || (otherTurn.QueuePriority == candidateTurn.QueuePriority && r.queueSequences[runID] < sequence) {
			return false
		}
	}
	return true
}

func (r *MemoryRepository) hasLiveConversationLeaseLocked(conversationID, exceptRunID string, now time.Time) bool {
	for runID, job := range r.Jobs {
		if runID == exceptRunID || r.Turns[job.TurnID].ConversationID != conversationID {
			continue
		}
		if job.State == workspaceagent.JobLeased && job.LeaseUntil != nil && job.LeaseUntil.After(now) {
			return true
		}
	}
	return false
}

func (r *MemoryRepository) Renew(_ context.Context, lease workspaceagent.Lease, ttl time.Duration) (workspaceagent.Lease, error) {
	if !workspaceagent.ValidLeaseTTL(ttl) {
		return workspaceagent.Lease{}, workspaceagent.ErrInvalid
	}
	r.Mu.Lock()
	defer r.Mu.Unlock()
	job, ok := r.Jobs[lease.Job.RunID]
	now := time.Now().UTC()
	if !ok || job.State != workspaceagent.JobLeased || job.LeaseToken != lease.Job.LeaseToken || job.LeaseUntil == nil || !job.LeaseUntil.After(now) {
		return workspaceagent.Lease{}, workspaceagent.ErrLeaseLost
	}
	until := now.Add(ttl)
	job.LeaseUntil, job.UpdatedAt = &until, now
	r.Jobs[job.RunID] = job
	return workspaceagent.Lease{Turn: CloneTurn(r.Turns[job.TurnID]), Job: cloneJob(job)}, nil
}

func jobLeaseValid(job workspaceagent.Job, ok bool, token string, now time.Time) bool {
	return ok && job.State == workspaceagent.JobLeased && job.LeaseToken == token && job.LeaseUntil != nil && job.LeaseUntil.After(now)
}

func (r *MemoryRepository) validateApplyLocked(lease workspaceagent.Lease, update workspaceagent.Update, now time.Time) (workspaceagent.Job, workspaceagent.Turn, error) {
	job, ok := r.Jobs[lease.Job.RunID]
	if !jobLeaseValid(job, ok, lease.Job.LeaseToken, now) {
		return workspaceagent.Job{}, workspaceagent.Turn{}, workspaceagent.ErrLeaseLost
	}
	turn := r.Turns[job.TurnID]
	if update.ExpectedRevision == 0 || update.Event.Type == "" || !workspaceagent.ValidUpdate(update) {
		return workspaceagent.Job{}, workspaceagent.Turn{}, workspaceagent.ErrInvalidTransition
	}
	if lease.Turn.Revision != update.ExpectedRevision || turn.Revision != update.ExpectedRevision {
		return workspaceagent.Job{}, workspaceagent.Turn{}, workspaceagent.ErrLeaseLost
	}
	return job, turn, nil
}

func (r *MemoryRepository) Apply(_ context.Context, lease workspaceagent.Lease, update workspaceagent.Update) (workspaceagent.Lease, workspaceagent.Event, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	now := time.Now().UTC()
	job, turn, err := r.validateApplyLocked(lease, update, now)
	if err != nil {
		return workspaceagent.Lease{}, workspaceagent.Event{}, err
	}
	turn.Revision++
	turn.NextEventSequence++
	turn.UpdatedAt = now
	event := cloneEvent(update.Event)
	event.TurnID, event.Sequence, event.OccurredAt = turn.ID, turn.NextEventSequence, now
	completedMsg := r.applyDispositionLocked(&turn, &job, update, now)
	r.enrichApplyEventLocked(&event, turn, update.Disposition, completedMsg)
	job.UpdatedAt = now
	r.Turns[turn.ID], r.Jobs[job.RunID] = turn, job
	event = r.AssignCursorLocked(event)
	r.Events[turn.ID] = append(r.Events[turn.ID], event)
	r.PublishLocked(event)
	return workspaceagent.Lease{Turn: CloneTurn(turn), Job: cloneJob(job)}, event, nil
}

func (r *MemoryRepository) applyDispositionLocked(turn *workspaceagent.Turn, job *workspaceagent.Job, update workspaceagent.Update, now time.Time) *workspaceagent.Message {
	switch update.Disposition {
	case workspaceagent.Checkpoint:
		turn.Status = workspaceagent.TurnRunning
		job.Checkpoint = append([]byte(nil), update.Checkpoint...)
	case workspaceagent.Complete:
		return r.applyCompleteDispositionLocked(turn, job, update, now)
	case workspaceagent.Retry:
		turn.Status, job.State = workspaceagent.TurnQueued, workspaceagent.JobQueued
		job.AvailableAt = update.RetryAt
		job.FailureCode, job.FailureMessage = update.FailureCode, update.FailureMessage
		job.Checkpoint = append([]byte(nil), update.Checkpoint...)
		clearLease(job)
	case workspaceagent.Fail:
		turn.Status, job.State = workspaceagent.TurnFailed, workspaceagent.JobFailed
		turn.FailureCode, turn.FailureMessage = update.FailureCode, update.FailureMessage
		turn.CompletedAt, job.CompletedAt = &now, &now
		job.FailureCode, job.FailureMessage = update.FailureCode, update.FailureMessage
		job.Checkpoint = append([]byte(nil), update.Checkpoint...)
		clearLease(job)
	}
	return nil
}

func (r *MemoryRepository) applyCompleteDispositionLocked(turn *workspaceagent.Turn, job *workspaceagent.Job, update workspaceagent.Update, now time.Time) *workspaceagent.Message {
	turn.Status, job.State = workspaceagent.TurnSucceeded, workspaceagent.JobSucceeded
	turn.CompletedAt, job.CompletedAt = &now, &now
	job.Checkpoint = append([]byte(nil), update.Checkpoint...)
	clearLease(job)
	message := workspaceagent.CloneMessageContent(*update.AssistantMessage)
	message.ConversationID = turn.ConversationID
	if message.TurnID == "" {
		message.TurnID = turn.ID
	}
	deliveredAt := r.nextConversationDeliveredAtLocked(turn.ConversationID, now)
	message.DeliveredAt = &deliveredAt
	if ord := workspaceagent.PGMessageCursor(message).Ordinal; ord > 0 {
		message.Ordinal = ord
	}
	r.Messages[message.ID] = message
	if !turn.SuppressMemoryCapture {
		delivery := workspaceagent.MemoryEvidenceDelivery{WorkspaceID: turn.WorkspaceID, CreatedAt: turn.CreatedAt, ID: "memory-evidence-" + turn.ID, TurnID: turn.ID, UserID: turn.UserID, ConversationID: turn.ConversationID}
		r.MemoryEvidence[delivery.ID] = memoryEvidenceEntry{value: delivery, state: "pending", availableAt: now}
	}
	return &message
}

func (r *MemoryRepository) enrichApplyEventLocked(event *workspaceagent.Event, turn workspaceagent.Turn, disposition workspaceagent.Disposition, completedMsg *workspaceagent.Message) {
	if disposition == workspaceagent.Complete && completedMsg != nil {
		event.Data = workspaceagent.EnrichTurnEventData(event.Data, turn, completedMsg, "")
		return
	}
	if event.Type != workspaceagent.EventTurnRunning {
		return
	}
	var runningMsg *workspaceagent.Message
	if msg, ok := r.Messages[turn.MessageID]; ok {
		copyMsg := workspaceagent.CloneMessageContent(msg)
		runningMsg = &copyMsg
	}
	event.Data = workspaceagent.EnrichTurnEventData(event.Data, turn, runningMsg, "running")
}
