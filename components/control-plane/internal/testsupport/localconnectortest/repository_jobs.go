package localconnectortest

import (
	"context"
	"sort"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
)

func (r *MemoryRepository) CreateOrAttachJob(_ context.Context, job localconnector.Job, now time.Time) (localconnector.Job, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.jobs == nil {
		r.jobs = map[string]localconnector.Job{}
	}
	if existing, ok := r.jobs[job.JobID]; ok {
		if !sameJobIdentity(existing, job) {
			return localconnector.Job{}, localconnector.ErrJobConflict
		}
		return cloneJob(existing), nil
	}
	saved := cloneJob(job)
	saved.Args = cloneStrings(job.Args)
	saved.Revision = 1
	saved.CreatedAt = now
	saved.UpdatedAt = now
	r.jobs[job.JobID] = saved
	return cloneJob(saved), nil
}

func (r *MemoryRepository) FindActiveJob(_ context.Context, userID, turnID, directoryID, command, argsSHA256 string) (localconnector.Job, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var best localconnector.Job
	found := false
	for _, j := range r.jobs {
		if !matchesActiveJobFilter(j, userID, turnID, directoryID, command, argsSHA256) {
			continue
		}
		if !found || j.CreatedAt.After(best.CreatedAt) {
			best = j
			found = true
		}
	}
	if !found {
		return localconnector.Job{}, localconnector.ErrJobNotFound
	}
	return cloneJob(best), nil
}

func matchesActiveJobFilter(j localconnector.Job, userID, turnID, directoryID, command, argsSHA256 string) bool {
	return j.UserID == userID && j.TurnID == turnID && j.DirectoryID == directoryID &&
		j.Command == command && j.ArgsSHA256 == argsSHA256 && !localconnector.IsTerminalJobState(j.State)
}

func (r *MemoryRepository) GetJob(_ context.Context, userID, jobID string) (localconnector.Job, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j, ok := r.jobs[jobID]
	if !ok || j.UserID != userID {
		return localconnector.Job{}, localconnector.ErrJobNotFound
	}
	return cloneJob(j), nil
}

func (r *MemoryRepository) ListJobs(_ context.Context, userID string, filter localconnector.JobListFilter) ([]localconnector.Job, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]localconnector.Job, 0)
	for _, j := range r.jobs {
		if !matchesListJobFilter(j, userID, filter) {
			continue
		}
		out = append(out, cloneJob(j))
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].JobID > out[j].JobID
	})
	limit := normalizeJobLimit(filter.Limit)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func matchesListJobFilter(j localconnector.Job, userID string, filter localconnector.JobListFilter) bool {
	if j.UserID != userID {
		return false
	}
	if filter.DirectoryID != "" && j.DirectoryID != filter.DirectoryID {
		return false
	}
	if filter.ConversationID != "" && j.ConversationID != filter.ConversationID {
		return false
	}
	if filter.TurnID != "" && j.TurnID != filter.TurnID {
		return false
	}
	return true
}

func (r *MemoryRepository) ApplyJobStatus(_ context.Context, userID string, payload localconnector.JobStatusPayload, leaseTTL time.Duration, now time.Time) (localconnector.Job, error) {
	if !validJobState(payload.State) {
		return localconnector.Job{}, localconnector.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	j, ok := r.jobs[payload.JobID]
	if !ok || j.UserID != userID {
		return localconnector.Job{}, localconnector.ErrJobNotFound
	}
	if err := validateStatusPayload(j, payload); err != nil {
		return localconnector.Job{}, err
	}
	if localconnector.IsTerminalJobState(j.State) {
		return cloneJob(j), nil
	}
	j.State = payload.State
	j.ExitCode = payload.ExitCode
	j.StdoutTail = payload.StdoutTail
	j.StderrTail = payload.StderrTail
	j.ErrorMessage = payload.ErrorMessage
	j.Revision++
	j.UpdatedAt = now
	if payload.State == localconnector.JobStateRunning && leaseTTL > 0 {
		exp := now.Add(leaseTTL)
		j.LeaseUntil = &exp
	} else {
		j.LeaseUntil = nil
	}
	r.jobs[payload.JobID] = j
	return cloneJob(j), nil
}

func (r *MemoryRepository) CancelUserActiveJobs(_ context.Context, userID, reason string, now time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, j := range r.jobs {
		if j.UserID != userID || localconnector.IsTerminalJobState(j.State) {
			continue
		}
		j.State = localconnector.JobStateCancelled
		j.ExitCode = -1
		j.ErrorMessage = reason
		j.LeaseUntil = nil
		j.Revision++
		j.UpdatedAt = now
		r.jobs[id] = j
	}
	return nil
}

func sameJobIdentity(a, b localconnector.Job) bool {
	return a.UserID == b.UserID && a.TurnID == b.TurnID && a.DirectoryID == b.DirectoryID &&
		a.Command == b.Command && a.ArgsSHA256 == b.ArgsSHA256
}

func validateStatusPayload(existing localconnector.Job, payload localconnector.JobStatusPayload) error {
	if payload.ArgsSHA256 != "" && existing.ArgsSHA256 != payload.ArgsSHA256 {
		return localconnector.ErrJobConflict
	}
	if payload.WorkspaceID != "" && existing.DirectoryID != payload.WorkspaceID {
		return localconnector.ErrJobConflict
	}
	if payload.Command != "" && existing.Command != payload.Command {
		return localconnector.ErrJobConflict
	}
	return nil
}

func validJobState(state string) bool {
	switch state {
	case localconnector.JobStateWaitingOnline, localconnector.JobStateRunning, localconnector.JobStateSucceeded, localconnector.JobStateFailed, localconnector.JobStateCancelled:
		return true
	default:
		return false
	}
}

func normalizeJobLimit(limit int) int {
	if limit <= 0 {
		return 50
	}
	if limit > 200 {
		return 200
	}
	return limit
}

func cloneStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, len(in))
	copy(out, in)
	return out
}

func cloneJob(j localconnector.Job) localconnector.Job {
	j.Args = cloneStrings(j.Args)
	if j.LeaseUntil != nil {
		ts := *j.LeaseUntil
		j.LeaseUntil = &ts
	}
	return j
}
