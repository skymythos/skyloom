package chattest

import (
	"context"
	"slices"
	"sort"
	"strings"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/schedule"
)

func (s *MemoryScheduleStore) MarkRunDispatched(_ context.Context, runID string, status workspaceagent.SkybotScheduleRunStatus, conversationID, turnID, inputMessageID string, sandboxGen uint64, heartbeatAt time.Time) error {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	run, ok := s.runs[runID]
	if !ok {
		return workspaceagent.ErrScheduleNotFound
	}
	if !isScheduleRunInFlight(run.Status) {
		return nil
	}
	if run.InputMessageID != "" && run.InputMessageID != inputMessageID {
		return nil
	}
	if inputMessageID != "" {
		run.InputMessageID = inputMessageID
	}
	run.Status = status
	if conversationID != "" {
		run.ConversationID = conversationID
	}
	if turnID != "" {
		run.TurnID = turnID
	}
	if sandboxGen > 0 {
		run.SandboxGeneration = sandboxGen
	}
	hb := heartbeatAt.UTC()
	run.LastHeartbeatAt, run.NextCheckAt = &hb, &hb
	s.runs[runID] = run
	if sched, exists := s.schedules[run.ScheduleID]; exists {
		sched.LastStatus = string(status)
		s.schedules[run.ScheduleID] = sched
	}
	return nil
}

func (s *MemoryScheduleStore) MarkRunRunningByTurn(_ context.Context, userID, workspaceID, conversationID, turnID string, sandboxGen uint64, heartbeatAt time.Time) error {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	for id, run := range s.runs {
		if run.UserID != userID || run.WorkspaceID != workspaceID ||
			run.ConversationID != conversationID || run.TurnID != turnID ||
			!isScheduleRunInFlight(run.Status) {
			continue
		}
		run.Status = workspaceagent.ScheduleRunRunning
		if sandboxGen > 0 {
			run.SandboxGeneration = sandboxGen
		}
		hb := heartbeatAt.UTC()
		run.LastHeartbeatAt = &hb
		s.runs[id] = run
		return nil
	}
	return nil
}

func (s *MemoryScheduleStore) TouchRunHeartbeat(_ context.Context, runID string, heartbeatAt time.Time) error {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	run, ok := s.runs[runID]
	if !ok {
		return workspaceagent.ErrScheduleNotFound
	}
	if !isScheduleRunInFlight(run.Status) {
		return nil
	}
	hb := heartbeatAt.UTC()
	run.LastHeartbeatAt = &hb
	s.runs[runID] = run
	return nil
}

func (s *MemoryScheduleStore) FinalizeRun(ctx context.Context, runID string, result workspaceagent.ScheduleRunFinalize) error {
	s.Mu.Lock()
	notifier, notification, err := s.finalizeRunLocked(runID, result)
	s.Mu.Unlock()
	if err == nil && notification != nil {
		workspaceagent.DispatchScheduleRunNotification(ctx, notifier, *notification)
	}
	return err
}

func (s *MemoryScheduleStore) FinalizeRunByTurn(ctx context.Context, userID, workspaceID, conversationID, turnID string, result workspaceagent.ScheduleRunFinalize) error {
	s.Mu.Lock()
	var notifier workspaceagent.SkybotScheduleRunNotifier
	var notification *workspaceagent.SkybotScheduleRunNotification
	var err error
	for id, run := range s.runs {
		if run.UserID == userID && run.WorkspaceID == workspaceID &&
			run.ConversationID == conversationID && run.TurnID == turnID &&
			isScheduleRunInFlight(run.Status) {
			notifier, notification, err = s.finalizeRunLocked(id, result)
			break
		}
	}
	s.Mu.Unlock()
	if err == nil && notification != nil {
		workspaceagent.DispatchScheduleRunNotification(ctx, notifier, *notification)
	}
	return err
}

func (s *MemoryScheduleStore) finalizeRunLocked(runID string, result workspaceagent.ScheduleRunFinalize) (workspaceagent.SkybotScheduleRunNotifier, *workspaceagent.SkybotScheduleRunNotification, error) {
	run, ok := s.runs[runID]
	if !ok {
		return nil, nil, workspaceagent.ErrScheduleNotFound
	}
	if !canFinalizeRunLocked(run, result) {
		return nil, nil, nil
	}
	applyScheduleRunFinalizeFields(&run, result)
	s.runs[runID] = run
	matchedSched := s.syncScheduleLastStateLocked(run)
	if s.notifier == nil || !workspaceagent.ShouldNotifyScheduleRun(run) {
		return nil, nil, nil
	}
	return s.notifier, &workspaceagent.SkybotScheduleRunNotification{Schedule: matchedSched, Run: cloneRun(run)}, nil
}

func canFinalizeRunLocked(run workspaceagent.SkybotScheduleRun, result workspaceagent.ScheduleRunFinalize) bool {
	if !isScheduleRunInFlight(run.Status) {
		return false
	}
	return !result.RequireUnstarted || (run.Status == workspaceagent.ScheduleRunClaimed && run.DispatchStartedAt == nil && run.CancelRequestedAt == nil)
}

func applyScheduleRunFinalizeFields(run *workspaceagent.SkybotScheduleRun, result workspaceagent.ScheduleRunFinalize) {
	fin := result.FinishedAt.UTC()
	if fin.IsZero() {
		fin = time.Now().UTC()
	}
	run.Status, run.Outcome = result.Status, result.Outcome
	run.TriageState = workspaceagent.NormalizeFinalTriage(result.Status, result.Outcome, result.TriageState)
	if result.InboxTitle != "" {
		run.InboxTitle = strings.TrimSpace(result.InboxTitle)
	}
	if result.InboxSummary != "" {
		run.InboxSummary = workspaceagent.TruncateInboxSummary(result.InboxSummary)
	}
	run.ErrorCode, run.ErrorMessage, run.FinishedAt = result.ErrorCode, result.ErrorMessage, &fin
	if run.TriageState == workspaceagent.ScheduleTriageArchived {
		run.ArchivedAt = &fin
	}
}

func (s *MemoryScheduleStore) RecordRunReport(ctx context.Context, source workspaceagent.ScheduleRunReportSource, report workspaceagent.ScheduleRunReport, now time.Time) (workspaceagent.SkybotScheduleRun, error) {
	if !source.Valid() {
		return workspaceagent.SkybotScheduleRun{}, workspaceagent.ErrInvalid
	}
	s.Mu.Lock()
	run, ok := s.runs[source.RunID]
	if !ok || !source.Matches(run) {
		s.Mu.Unlock()
		return workspaceagent.SkybotScheduleRun{}, workspaceagent.ErrScheduleNotFound
	}
	sched := s.scheduleForRunLocked(run)
	outcome, triage := workspaceagent.ReconcileRunOutcome(workspaceagent.TurnSucceeded, &report, sched.AutoArchive)
	if !isScheduleRunInFlight(run.Status) && !reportMatchesFinalizedRun(run, report, outcome) {
		s.Mu.Unlock()
		return workspaceagent.SkybotScheduleRun{}, workspaceagent.ErrScheduleConflict
	}
	notifier, notification, err := s.finalizeRunLocked(source.RunID, workspaceagent.ScheduleRunFinalize{
		Status: workspaceagent.ScheduleRunCompleted, Outcome: outcome, TriageState: triage,
		InboxTitle: report.Title, InboxSummary: report.Summary, FinishedAt: now.UTC(),
	})
	recorded := cloneRun(s.runs[source.RunID])
	s.Mu.Unlock()
	if err == nil && notification != nil {
		workspaceagent.DispatchScheduleRunNotification(ctx, notifier, *notification)
	}
	return recorded, err
}

func (s *MemoryScheduleStore) ClaimRunsForCheck(_ context.Context, now time.Time, limit int) ([]workspaceagent.SkybotScheduleRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 64
	}
	s.Mu.Lock()
	defer s.Mu.Unlock()
	out := make([]workspaceagent.SkybotScheduleRun, 0)
	for _, run := range s.runs {
		if isScheduleRunInFlight(run.Status) && !runCheckAt(run).After(now) {
			out = append(out, cloneRun(run))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		lhs, rhs := runCheckAt(out[i]), runCheckAt(out[j])
		if lhs.Equal(rhs) {
			return out[i].ID < out[j].ID
		}
		return lhs.Before(rhs)
	})
	out = out[:min(limit, len(out))]
	next := now.UTC().Add(schedule.CheckLease)
	for i := range out {
		out[i].NextCheckAt = &next
		s.runs[out[i].ID] = cloneRun(out[i])
	}
	return out, nil
}

func runCheckAt(run workspaceagent.SkybotScheduleRun) time.Time {
	if run.NextCheckAt != nil {
		return *run.NextCheckAt
	}
	return run.StartedAt
}

func (s *MemoryScheduleStore) BeginRunDispatch(_ context.Context, runID string, sandboxGen uint64, at time.Time) (bool, error) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	run, ok := s.runs[runID]
	if !ok || run.Status != workspaceagent.ScheduleRunClaimed || run.ScheduleSnapshot == nil || run.DispatchStartedAt != nil || run.CancelRequestedAt != nil {
		return false, nil
	}
	current, found := s.schedules[run.ScheduleID]
	if !found || current.Generation != run.Generation {
		return false, nil
	}
	if !run.CanDispatchWhenPaused(current.Status) {
		return false, nil
	}
	next := at.UTC().Add(schedule.ClaimLease)
	run.DispatchStartedAt, run.NextCheckAt, run.SandboxGeneration = &at, &next, sandboxGen
	s.runs[runID] = run
	return true, nil
}

func (s *MemoryScheduleStore) SetRunNeedsReview(_ context.Context, runID string, code, message string) (bool, error) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	run, ok := s.runs[runID]
	if !ok || !isScheduleRunInFlight(run.Status) || run.ErrorCode == code || run.CancelRequestedAt != nil {
		return false, nil
	}
	run.ErrorCode, run.ErrorMessage, run.InboxSummary = code, message, message
	run.TriageState, run.ReadAt, run.ArchivedAt = workspaceagent.ScheduleTriagePendingReview, nil, nil
	s.runs[runID] = run
	return true, nil
}

func (s *MemoryScheduleStore) RequestRunCancellation(_ context.Context, runID string, reason schedule.CancelReason, at time.Time) (workspaceagent.SkybotScheduleRun, error) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	run, ok := s.runs[runID]
	if !ok || !isScheduleRunInFlight(run.Status) {
		return workspaceagent.SkybotScheduleRun{}, workspaceagent.ErrScheduleNotFound
	}
	if run.CancelRequestedAt == nil {
		run.CancelRequestedAt, run.CancelReason = &at, reason
	}
	run.ErrorCode, run.ErrorMessage = "schedule.cancel_pending", "取消请求已记录，正在核对执行结果。"
	s.runs[runID] = run
	return cloneRun(run), nil
}

func (s *MemoryScheduleStore) ActiveRunForSchedule(_ context.Context, userID, workspaceID, scheduleID string) (workspaceagent.SkybotScheduleRun, error) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	for _, run := range s.runs {
		if run.ScheduleID == scheduleID && run.UserID == userID && run.WorkspaceID == workspaceID && isScheduleRunInFlight(run.Status) {
			return cloneRun(run), nil
		}
	}
	return workspaceagent.SkybotScheduleRun{}, workspaceagent.ErrScheduleNotFound
}

func (s *MemoryScheduleStore) ListRuns(_ context.Context, userID, workspaceID, scheduleID string, limit int) ([]workspaceagent.SkybotScheduleRun, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if item, ok := s.schedules[scheduleID]; !ok || item.UserID != userID || item.WorkspaceID != workspaceID {
		return nil, workspaceagent.ErrScheduleNotFound
	}
	out := make([]workspaceagent.SkybotScheduleRun, 0)
	for _, run := range s.runs {
		if run.ScheduleID == scheduleID && run.UserID == userID {
			out = append(out, cloneRun(run))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	if len(out) > limit {
		out = slices.Clone(out[:limit])
	}
	return out, nil
}

func (s *MemoryScheduleStore) ListTriage(_ context.Context, userID, workspaceID, filter string, limit int) (workspaceagent.SkybotScheduleTriagePage, error) {
	if limit <= 0 || limit > 100 {
		limit = 40
	}
	s.Mu.Lock()
	defer s.Mu.Unlock()
	items := make([]workspaceagent.SkybotScheduleTriageItem, 0)
	unread := 0
	for _, run := range s.runs {
		if run.UserID != userID || run.WorkspaceID != workspaceID {
			continue
		}
		if run.TriageState == workspaceagent.ScheduleTriagePendingReview && run.ReadAt == nil {
			unread++
		}
		if !matchesTriageFilter(run, filter) {
			continue
		}
		sched := s.schedules[run.ScheduleID]
		items = append(items, workspaceagent.SkybotScheduleTriageItem{
			Run:          cloneRun(run),
			ScheduleName: sched.Name,
			SessionMode:  sched.SessionMode,
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Run.StartedAt.After(items[j].Run.StartedAt) })
	if len(items) > limit {
		items = items[:limit]
	}
	return workspaceagent.SkybotScheduleTriagePage{Items: items, UnreadCount: unread}, nil
}

func matchesTriageFilter(run workspaceagent.SkybotScheduleRun, filter string) bool {
	if run.TriageState == workspaceagent.ScheduleTriageNone || run.TriageState == "" {
		return false
	}
	switch filter {
	case "unread":
		return run.TriageState == workspaceagent.ScheduleTriagePendingReview && run.ReadAt == nil
	case "archived":
		return run.TriageState == workspaceagent.ScheduleTriageArchived
	default:
		return run.TriageState != workspaceagent.ScheduleTriageArchived
	}
}

func (s *MemoryScheduleStore) MarkRunRead(_ context.Context, userID, workspaceID, runID string, read bool, now time.Time) (workspaceagent.SkybotScheduleRun, error) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	run, ok := s.runs[runID]
	if !ok || run.UserID != userID || run.WorkspaceID != workspaceID {
		return workspaceagent.SkybotScheduleRun{}, workspaceagent.ErrScheduleNotFound
	}
	nowUTC := now.UTC()
	if read {
		run.TriageState = workspaceagent.MarkTriageRead(run.TriageState)
		if run.ReadAt == nil {
			run.ReadAt = &nowUTC
		}
	} else if run.TriageState != workspaceagent.ScheduleTriageArchived {
		run.TriageState, run.ReadAt = workspaceagent.ScheduleTriagePendingReview, nil
	}
	s.runs[runID] = run
	return cloneRun(run), nil
}

func (s *MemoryScheduleStore) MarkConversationRunsRead(_ context.Context, userID, workspaceID, conversationID string, now time.Time) (int, error) {
	if strings.TrimSpace(conversationID) == "" {
		return 0, nil
	}
	s.Mu.Lock()
	defer s.Mu.Unlock()
	nowUTC := now.UTC()
	updated := 0
	for id, run := range s.runs {
		if run.UserID != userID || run.WorkspaceID != workspaceID ||
			run.ConversationID != conversationID ||
			run.TriageState != workspaceagent.ScheduleTriagePendingReview || run.ReadAt != nil {
			continue
		}
		run.TriageState, run.ReadAt = workspaceagent.ScheduleTriageRead, &nowUTC
		s.runs[id] = run
		updated++
	}
	return updated, nil
}

func (s *MemoryScheduleStore) ArchiveRun(_ context.Context, userID, workspaceID, runID string, now time.Time) (workspaceagent.SkybotScheduleRun, error) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	run, ok := s.runs[runID]
	if !ok || run.UserID != userID || run.WorkspaceID != workspaceID {
		return workspaceagent.SkybotScheduleRun{}, workspaceagent.ErrScheduleNotFound
	}
	if run.Status == workspaceagent.ScheduleRunFailed || run.Outcome == workspaceagent.ScheduleOutcomeFailed {
		return workspaceagent.SkybotScheduleRun{}, workspaceagent.ErrScheduleFailureArchive
	}
	nowUTC := now.UTC()
	run.TriageState, run.ArchivedAt = workspaceagent.ScheduleTriageArchived, &nowUTC
	if run.ReadAt == nil {
		run.ReadAt = &nowUTC
	}
	s.runs[runID] = run
	return cloneRun(run), nil
}

func (s *MemoryScheduleStore) BatchTriageRuns(_ context.Context, userID, workspaceID, action string, runIDs []string, now time.Time) (int, error) {
	if action != "mark_read" && action != "archive" {
		return 0, workspaceagent.ErrInvalid
	}
	filterIDs := buildScheduleRunIDFilter(runIDs)
	s.Mu.Lock()
	defer s.Mu.Unlock()
	nowUTC := now.UTC()
	updated := 0
	for id, run := range s.runs {
		if !matchesBatchTriageTarget(run, userID, workspaceID, filterIDs) {
			continue
		}
		next, changed := applyMemoryBatchTriage(run, action, nowUTC)
		if !changed {
			continue
		}
		s.runs[id] = next
		updated++
	}
	return updated, nil
}

func buildScheduleRunIDFilter(runIDs []string) map[string]struct{} {
	filterIDs := make(map[string]struct{}, len(runIDs))
	for _, id := range runIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			filterIDs[trimmed] = struct{}{}
		}
	}
	return filterIDs
}

func matchesBatchTriageTarget(run workspaceagent.SkybotScheduleRun, userID, workspaceID string, filterIDs map[string]struct{}) bool {
	if run.UserID != userID || run.WorkspaceID != workspaceID {
		return false
	}
	if len(filterIDs) == 0 {
		return true
	}
	_, ok := filterIDs[run.ID]
	return ok
}

func applyMemoryBatchTriage(run workspaceagent.SkybotScheduleRun, action string, nowUTC time.Time) (workspaceagent.SkybotScheduleRun, bool) {
	if action == "mark_read" {
		if run.TriageState != workspaceagent.ScheduleTriagePendingReview || run.ReadAt != nil {
			return run, false
		}
		run.TriageState, run.ReadAt = workspaceagent.ScheduleTriageRead, &nowUTC
		return run, true
	}
	if isNonArchivableScheduleRun(run) {
		return run, false
	}
	run.TriageState, run.ArchivedAt = workspaceagent.ScheduleTriageArchived, &nowUTC
	if run.ReadAt == nil {
		run.ReadAt = &nowUTC
	}
	return run, true
}

func isNonArchivableScheduleRun(run workspaceagent.SkybotScheduleRun) bool {
	return run.Status == workspaceagent.ScheduleRunFailed ||
		run.Outcome == workspaceagent.ScheduleOutcomeFailed ||
		run.TriageState == workspaceagent.ScheduleTriageArchived ||
		run.TriageState == workspaceagent.ScheduleTriageNone ||
		run.TriageState == ""
}
