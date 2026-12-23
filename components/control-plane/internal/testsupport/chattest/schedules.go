package chattest

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/schedule"
)

type MemoryScheduleStore struct {
	Mu        sync.Mutex
	schedules map[string]workspaceagent.SkybotSchedule
	runs      map[string]workspaceagent.SkybotScheduleRun
	notifier  workspaceagent.SkybotScheduleRunNotifier
}

func NewMemoryScheduleStore() *MemoryScheduleStore {
	return &MemoryScheduleStore{
		schedules: map[string]workspaceagent.SkybotSchedule{},
		runs:      map[string]workspaceagent.SkybotScheduleRun{},
	}
}

func (s *MemoryScheduleStore) SetRunNotifier(notifier workspaceagent.SkybotScheduleRunNotifier) error {
	if s == nil || notifier == nil {
		return workspaceagent.ErrInvalid
	}
	s.Mu.Lock()
	s.notifier = notifier
	s.Mu.Unlock()
	return nil
}

func (s *MemoryScheduleStore) Create(_ context.Context, userID, workspaceID string, input workspaceagent.SkybotScheduleInput, now time.Time) (workspaceagent.SkybotSchedule, error) {
	clean, nextRun, err := workspaceagent.ValidateScheduleInput(input, now)
	if err != nil {
		return workspaceagent.SkybotSchedule{}, err
	}
	id, err := workspaceagent.NewScheduleID("skybot-sched-")
	if err != nil {
		return workspaceagent.SkybotSchedule{}, err
	}
	nowUTC := now.UTC()
	status := workspaceagent.ScheduleStatusPaused
	var nextPtr *time.Time
	if clean.Enabled {
		status = workspaceagent.ScheduleStatusActive
		nextPtr = &nextRun
	}
	item := workspaceagent.SkybotSchedule{
		ID: id, UserID: userID, WorkspaceID: workspaceID,
		ProjectID: clean.ProjectID, ConversationID: clean.ConversationID,
		Name: clean.Name, ScheduleKind: clean.ScheduleKind, Status: status,
		CronExpr: clean.CronExpr, RunAt: cloneTimePtr(clean.RunAt), UntilAt: cloneTimePtr(clean.UntilAt),
		ScheduleSpec: cloneBytes(clean.ScheduleSpec), Timezone: clean.Timezone, Prompt: clean.Prompt,
		SessionMode: clean.SessionMode, AutoArchive: clean.AutoArchive, ActionMode: clean.ActionMode,
		MaxDurationSeconds: cloneIntPtr(clean.MaxDurationSeconds), ModelAuthoredPrompt: clean.ModelAuthoredPrompt,
		RuntimeID: clean.RuntimeID, ModelGatewayID: clean.ModelGatewayID, ModelID: clean.ModelID,
		Enabled: clean.Enabled, Generation: 1, GraceSeconds: clean.GraceSeconds,
		RetentionKeepRuns: clean.RetentionKeepRuns, CaptureMemory: clean.CaptureMemory,
		NextRunAt: nextPtr, CreatedAt: nowUTC, UpdatedAt: nowUTC,
	}
	s.Mu.Lock()
	s.schedules[id] = item
	s.Mu.Unlock()
	return cloneSchedule(item), nil
}

func (s *MemoryScheduleStore) Get(_ context.Context, userID, workspaceID, scheduleID string) (workspaceagent.SkybotSchedule, error) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	item, ok := s.schedules[scheduleID]
	if !ok || item.UserID != userID || item.WorkspaceID != workspaceID {
		return workspaceagent.SkybotSchedule{}, workspaceagent.ErrScheduleNotFound
	}
	return s.enrichScheduleLocked(item), nil
}

func (s *MemoryScheduleStore) GetByID(_ context.Context, scheduleID string) (workspaceagent.SkybotSchedule, error) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	item, ok := s.schedules[scheduleID]
	if !ok {
		return workspaceagent.SkybotSchedule{}, workspaceagent.ErrScheduleNotFound
	}
	return s.enrichScheduleLocked(item), nil
}

func (s *MemoryScheduleStore) List(_ context.Context, userID, workspaceID string) ([]workspaceagent.SkybotSchedule, error) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	out := make([]workspaceagent.SkybotSchedule, 0)
	for _, item := range s.schedules {
		if item.UserID == userID && item.WorkspaceID == workspaceID {
			out = append(out, s.enrichScheduleLocked(item))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (s *MemoryScheduleStore) Update(_ context.Context, userID, workspaceID, scheduleID string, input workspaceagent.SkybotScheduleInput, now time.Time) (workspaceagent.SkybotSchedule, error) {
	clean, nextRun, err := workspaceagent.ValidateScheduleInput(input, now)
	if err != nil {
		return workspaceagent.SkybotSchedule{}, err
	}
	s.Mu.Lock()
	defer s.Mu.Unlock()
	item, ok := s.schedules[scheduleID]
	if !ok || item.UserID != userID || item.WorkspaceID != workspaceID {
		return workspaceagent.SkybotSchedule{}, workspaceagent.ErrScheduleNotFound
	}
	applyScheduleUpdate(&item, clean, nextRun, now.UTC())
	s.schedules[scheduleID] = item
	return s.enrichScheduleLocked(item), nil
}

func applyScheduleUpdate(item *workspaceagent.SkybotSchedule, clean workspaceagent.SkybotScheduleInput, nextRun, nowUTC time.Time) {
	item.ProjectID, item.ConversationID = clean.ProjectID, clean.ConversationID
	item.Name, item.ScheduleKind = clean.Name, clean.ScheduleKind
	item.CronExpr, item.Timezone, item.Prompt = clean.CronExpr, clean.Timezone, clean.Prompt
	item.RunAt, item.UntilAt = cloneTimePtr(clean.RunAt), cloneTimePtr(clean.UntilAt)
	item.ScheduleSpec = cloneBytes(clean.ScheduleSpec)
	item.SessionMode, item.AutoArchive, item.ActionMode = clean.SessionMode, clean.AutoArchive, clean.ActionMode
	item.MaxDurationSeconds = cloneIntPtr(clean.MaxDurationSeconds)
	item.RuntimeID, item.ModelGatewayID, item.ModelID = clean.RuntimeID, clean.ModelGatewayID, clean.ModelID
	item.Enabled, item.GraceSeconds = clean.Enabled, clean.GraceSeconds
	item.RetentionKeepRuns, item.CaptureMemory = clean.RetentionKeepRuns, clean.CaptureMemory
	item.Generation++
	item.UpdatedAt = nowUTC
	if item.Enabled {
		item.Status, item.CompletedReason, item.NextRunAt = workspaceagent.ScheduleStatusActive, "", &nextRun
	} else {
		item.Status, item.NextRunAt = workspaceagent.ScheduleStatusPaused, nil
	}
}

func (s *MemoryScheduleStore) Complete(_ context.Context, userID, workspaceID, scheduleID, reason string, now time.Time) (workspaceagent.SkybotSchedule, error) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	item, ok := s.schedules[scheduleID]
	if !ok || item.UserID != userID || item.WorkspaceID != workspaceID {
		return workspaceagent.SkybotSchedule{}, workspaceagent.ErrScheduleNotFound
	}
	item.Status, item.Enabled, item.NextRunAt = workspaceagent.ScheduleStatusCompleted, false, nil
	item.CompletedReason = strings.TrimSpace(reason)
	item.Generation++
	item.UpdatedAt = now.UTC()
	s.schedules[scheduleID] = item
	return s.enrichScheduleLocked(item), nil
}

func (s *MemoryScheduleStore) Delete(_ context.Context, userID, workspaceID, scheduleID string, _ time.Time) error {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	item, ok := s.schedules[scheduleID]
	if !ok || item.UserID != userID || item.WorkspaceID != workspaceID {
		return workspaceagent.ErrScheduleNotFound
	}
	delete(s.schedules, scheduleID)
	return nil
}

func (s *MemoryScheduleStore) ClaimDue(_ context.Context, now time.Time, limit int) ([]workspaceagent.ClaimedScheduleRun, error) {
	if limit <= 0 {
		limit = 32
	}
	nowUTC := now.UTC()
	s.Mu.Lock()
	defer s.Mu.Unlock()
	candidates := s.dueCandidatesLocked(nowUTC)
	claimed := make([]workspaceagent.ClaimedScheduleRun, 0, min(limit, len(candidates)))
	for _, item := range candidates {
		if len(claimed) >= limit {
			break
		}
		if res, ok := s.claimOneLocked(item, nowUTC); ok {
			claimed = append(claimed, res)
		}
	}
	return claimed, nil
}

func (s *MemoryScheduleStore) dueCandidatesLocked(nowUTC time.Time) []workspaceagent.SkybotSchedule {
	out := make([]workspaceagent.SkybotSchedule, 0)
	for _, item := range s.schedules {
		if item.Enabled && item.Status == workspaceagent.ScheduleStatusActive && item.NextRunAt != nil && !item.NextRunAt.After(nowUTC) {
			out = append(out, item)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].NextRunAt.Before(*out[j].NextRunAt) })
	return out
}

func (s *MemoryScheduleStore) claimOneLocked(item workspaceagent.SkybotSchedule, nowUTC time.Time) (workspaceagent.ClaimedScheduleRun, bool) {
	scheduledFor := item.NextRunAt.UTC()
	nextRun, collapsed, completed, err := workspaceagent.ComputeNextScheduleFire(item, scheduledFor, nowUTC)
	if err != nil {
		item.LastStatus, item.LastError, item.UpdatedAt = "failed", "invalid schedule configuration", nowUTC
		item.Enabled, item.Status, item.NextRunAt = false, workspaceagent.ScheduleStatusPaused, nil
		s.schedules[item.ID] = item
		return workspaceagent.ClaimedScheduleRun{}, false
	}
	workspaceagent.ApplyNextFireState(&item, nextRun, completed, nowUTC)
	runID, err := workspaceagent.NewScheduleID("skybot-srun-")
	if err != nil {
		return workspaceagent.ClaimedScheduleRun{}, false
	}
	if s.hasInFlightLocked(item.ID) {
		s.recordSkippedOverlapLocked(&item, runID, scheduledFor, collapsed, nowUTC)
		return workspaceagent.ClaimedScheduleRun{}, false
	}
	run := workspaceagent.SkybotScheduleRun{
		ID: runID, ScheduleID: item.ID, UserID: item.UserID, WorkspaceID: item.WorkspaceID,
		Generation: item.Generation, IdempotencyKey: workspaceagent.ScheduleIdempotencyKey(item.ID, item.Generation, scheduledFor),
		ScheduledFor: scheduledFor, CollapsedCount: collapsed, Status: workspaceagent.ScheduleRunClaimed,
		Outcome: workspaceagent.ScheduleOutcomeNone, TriageState: workspaceagent.ScheduleTriageNone,
		LastHeartbeatAt: &nowUTC, StartedAt: nowUTC,
	}
	snapshot, nextCheck := cloneSchedule(item), nowUTC.Add(schedule.ClaimLease)
	run.ScheduleSnapshot, run.NextCheckAt = &snapshot, &nextCheck
	s.runs[run.ID] = run
	s.schedules[item.ID] = item
	return workspaceagent.ClaimedScheduleRun{Schedule: cloneSchedule(item), Run: cloneRun(run)}, true
}

func (s *MemoryScheduleStore) recordSkippedOverlapLocked(item *workspaceagent.SkybotSchedule, runID string, scheduledFor time.Time, collapsed int, nowUTC time.Time) {
	run := workspaceagent.SkybotScheduleRun{
		ID: runID, ScheduleID: item.ID, UserID: item.UserID, WorkspaceID: item.WorkspaceID,
		Generation: item.Generation, IdempotencyKey: workspaceagent.ScheduleIdempotencyKey(item.ID, item.Generation, scheduledFor) + ":skip:" + runID,
		ScheduledFor: scheduledFor, CollapsedCount: collapsed, Status: workspaceagent.ScheduleRunSkippedRunning,
		Outcome: workspaceagent.ScheduleOutcomeNone, TriageState: workspaceagent.ScheduleTriageNone,
		StartedAt: nowUTC, FinishedAt: &nowUTC,
	}
	s.runs[run.ID] = run
	item.LastStatus = string(workspaceagent.ScheduleRunSkippedRunning)
	s.schedules[item.ID] = *item
}

func (s *MemoryScheduleStore) ClaimManual(_ context.Context, userID, workspaceID, scheduleID string, now time.Time) (workspaceagent.ClaimedScheduleRun, error) {
	nowUTC := now.UTC()
	s.Mu.Lock()
	defer s.Mu.Unlock()
	item, ok := s.schedules[scheduleID]
	if !ok || item.UserID != userID || item.WorkspaceID != workspaceID {
		return workspaceagent.ClaimedScheduleRun{}, workspaceagent.ErrScheduleNotFound
	}
	if s.hasInFlightLocked(item.ID) {
		return workspaceagent.ClaimedScheduleRun{}, workspaceagent.ErrScheduleConflict
	}
	runID, err := workspaceagent.NewScheduleID("skybot-srun-")
	if err != nil {
		return workspaceagent.ClaimedScheduleRun{}, err
	}
	run := workspaceagent.SkybotScheduleRun{
		ID: runID, ScheduleID: item.ID, UserID: item.UserID, WorkspaceID: item.WorkspaceID,
		Generation: item.Generation, IdempotencyKey: "skybot-schedule-manual:" + item.ID + ":" + runID,
		ScheduledFor: nowUTC, Status: workspaceagent.ScheduleRunClaimed,
		Outcome: workspaceagent.ScheduleOutcomeNone, TriageState: workspaceagent.ScheduleTriageNone,
		LastHeartbeatAt: &nowUTC, StartedAt: nowUTC,
	}
	snapshot, nextCheck := cloneSchedule(item), nowUTC.Add(schedule.ClaimLease)
	run.ScheduleSnapshot, run.NextCheckAt = &snapshot, &nextCheck
	s.runs[run.ID] = run
	return workspaceagent.ClaimedScheduleRun{Schedule: cloneSchedule(item), Run: cloneRun(run)}, nil
}

func (s *MemoryScheduleStore) hasInFlightLocked(scheduleID string) bool {
	for _, run := range s.runs {
		if run.ScheduleID == scheduleID && isScheduleRunInFlight(run.Status) {
			return true
		}
	}
	return false
}

func isScheduleRunInFlight(status workspaceagent.SkybotScheduleRunStatus) bool {
	return status == workspaceagent.ScheduleRunClaimed || status == workspaceagent.ScheduleRunWaking || status == workspaceagent.ScheduleRunRunning
}

func (s *MemoryScheduleStore) enrichScheduleLocked(item workspaceagent.SkybotSchedule) workspaceagent.SkybotSchedule {
	out := cloneSchedule(item)
	out.UnreadCount, out.ActiveRunID, out.LatestRunTitle, out.LatestRunSummary, out.LatestRunOutcome = 0, "", "", "", ""
	var latestFinishedAt time.Time
	for _, run := range s.runs {
		if run.ScheduleID != item.ID {
			continue
		}
		if run.TriageState == workspaceagent.ScheduleTriagePendingReview && run.ReadAt == nil {
			out.UnreadCount++
		}
		if isScheduleRunInFlight(run.Status) {
			out.ActiveRunID = run.ID
		}
		latestFinishedAt = applyLatestFinishedRun(&out, run, latestFinishedAt)
	}
	return out
}

func applyLatestFinishedRun(out *workspaceagent.SkybotSchedule, run workspaceagent.SkybotScheduleRun, latestFinishedAt time.Time) time.Time {
	if run.Status != workspaceagent.ScheduleRunCompleted && run.Status != workspaceagent.ScheduleRunFailed {
		return latestFinishedAt
	}
	if !latestFinishedAt.IsZero() && !run.StartedAt.After(latestFinishedAt) {
		return latestFinishedAt
	}
	out.LatestRunTitle, out.LatestRunSummary = run.InboxTitle, run.InboxSummary
	if run.Outcome != "" && run.Outcome != workspaceagent.ScheduleOutcomeNone {
		out.LatestRunOutcome = run.Outcome
	}
	return run.StartedAt
}

func cloneTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := t.UTC()
	return &v
}

func cloneIntPtr(v *int) *int {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func cloneBytes(b []byte) []byte {
	if len(b) == 0 {
		return nil
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

func cloneSchedule(item workspaceagent.SkybotSchedule) workspaceagent.SkybotSchedule {
	item.RunAt, item.UntilAt = cloneTimePtr(item.RunAt), cloneTimePtr(item.UntilAt)
	item.NextRunAt, item.LastRunAt = cloneTimePtr(item.NextRunAt), cloneTimePtr(item.LastRunAt)
	item.MaxDurationSeconds = cloneIntPtr(item.MaxDurationSeconds)
	item.ScheduleSpec = cloneBytes(item.ScheduleSpec)
	return item
}

func cloneRun(run workspaceagent.SkybotScheduleRun) workspaceagent.SkybotScheduleRun {
	run.LastHeartbeatAt, run.ReadAt = cloneTimePtr(run.LastHeartbeatAt), cloneTimePtr(run.ReadAt)
	run.ArchivedAt, run.FinishedAt = cloneTimePtr(run.ArchivedAt), cloneTimePtr(run.FinishedAt)
	run.DispatchStartedAt, run.NextCheckAt, run.CancelRequestedAt = cloneTimePtr(run.DispatchStartedAt), cloneTimePtr(run.NextCheckAt), cloneTimePtr(run.CancelRequestedAt)
	if run.ScheduleSnapshot != nil {
		snapshot := cloneSchedule(*run.ScheduleSnapshot)
		run.ScheduleSnapshot = &snapshot
	}
	return run
}

func (s *MemoryScheduleStore) syncScheduleLastStateLocked(run workspaceagent.SkybotScheduleRun) workspaceagent.SkybotSchedule {
	if sched, exists := s.schedules[run.ScheduleID]; exists {
		sched.LastStatus, sched.LastError, sched.LastRunAt, sched.UpdatedAt = string(run.Status), run.ErrorMessage, run.FinishedAt, *run.FinishedAt
		s.schedules[run.ScheduleID] = sched
		return cloneSchedule(sched)
	}
	if run.ScheduleSnapshot != nil {
		return cloneSchedule(*run.ScheduleSnapshot)
	}
	return workspaceagent.SkybotSchedule{ID: run.ScheduleID, UserID: run.UserID, WorkspaceID: run.WorkspaceID, Name: run.InboxTitle}
}

func (s *MemoryScheduleStore) scheduleForRunLocked(run workspaceagent.SkybotScheduleRun) workspaceagent.SkybotSchedule {
	if run.ScheduleSnapshot != nil {
		return *run.ScheduleSnapshot
	}
	return s.schedules[run.ScheduleID]
}

func reportMatchesFinalizedRun(run workspaceagent.SkybotScheduleRun, report workspaceagent.ScheduleRunReport, outcome workspaceagent.ScheduleRunOutcome) bool {
	return run.Status == workspaceagent.ScheduleRunCompleted &&
		run.Outcome == outcome &&
		run.InboxTitle == strings.TrimSpace(report.Title) &&
		run.InboxSummary == workspaceagent.TruncateInboxSummary(report.Summary)
}
