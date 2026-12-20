package localconnector

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const (
	defaultListJobsLimit   = 30
	maxListJobsLimit       = 100
	staleJobOfflineHorizon = 24 * time.Hour
	staleJobPollRPCTimeout = 3 * time.Second
)

// JobListFilter 描述按当前用户检索本机命令执行作业的过滤条件。
type JobListFilter struct {
	DirectoryID    string
	ConversationID string
	TurnID         string
	Limit          int
}

// WorkspaceJobEntry 描述面向 Console 工作区与执行卡片的本机命令执行快照。
type WorkspaceJobEntry struct {
	JobID          string    `json:"jobId"`
	WorkspaceID    string    `json:"workspaceId"`
	ConversationID string    `json:"conversationId"`
	TurnID         string    `json:"turnId"`
	DirectoryID    string    `json:"directoryId"`
	Command        string    `json:"command"`
	Args           []string  `json:"args"`
	State          string    `json:"state"`
	ExitCode       int       `json:"exitCode"`
	StdoutTail     string    `json:"stdoutTail"`
	StderrTail     string    `json:"stderrTail"`
	ErrorMessage   string    `json:"errorMessage,omitempty"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

// WorkspaceJobsResult 为 ListWorkspaceJobs 响应载体。
type WorkspaceJobsResult struct {
	Jobs []WorkspaceJobEntry `json:"jobs"`
}

// ListWorkspaceJobs 返回当前用户有权限查看的在跑与近期本机命令执行记录。
func (s *Service) ListWorkspaceJobs(ctx context.Context, userID string, filter JobListFilter) (WorkspaceJobsResult, error) {
	trimmedUser := strings.TrimSpace(userID)
	if trimmedUser == "" {
		return WorkspaceJobsResult{}, ErrInvalid
	}
	if s.currentTier(ctx, trimmedUser) == TierWorkstation {
		return WorkspaceJobsResult{}, ErrWorkstationMutuallyExcl
	}
	normalized, ok, err := s.normalizeJobFilter(ctx, trimmedUser, filter)
	if err != nil {
		return WorkspaceJobsResult{}, err
	}
	if !ok {
		return WorkspaceJobsResult{Jobs: []WorkspaceJobEntry{}}, nil
	}
	jobs, err := s.repo.ListJobs(ctx, trimmedUser, normalized)
	if err != nil {
		return WorkspaceJobsResult{}, err
	}
	jobs = s.reconcileStaleJobsOnRead(ctx, trimmedUser, jobs)
	entries := make([]WorkspaceJobEntry, 0, len(jobs))
	for _, job := range jobs {
		entries = append(entries, toWorkspaceJobEntry(job))
	}
	return WorkspaceJobsResult{Jobs: entries}, nil
}

func (s *Service) reconcileStaleJobsOnRead(ctx context.Context, userID string, jobs []Job) []Job {
	if len(jobs) == 0 || s.hub == nil {
		return jobs
	}
	now := s.now()
	leaseTTL := s.effectiveJobLeaseTTL()
	online := s.hub.IsOnline(userID)
	for i := range jobs {
		job := jobs[i]
		if IsTerminalJobState(job.State) || s.hasActiveWaiter(job.JobID) {
			continue
		}
		if updated, ok := s.reconcileSingleStaleJob(ctx, userID, job, online, now, leaseTTL); ok {
			jobs[i] = updated
		}
	}
	return jobs
}

func (s *Service) reconcileSingleStaleJob(ctx context.Context, userID string, job Job, online bool, now time.Time, leaseTTL time.Duration) (Job, bool) {
	if !online {
		if now.Sub(job.UpdatedAt) > staleJobOfflineHorizon {
			return s.markJobFailed(ctx, job, "local-connector job expired without heartbeat")
		}
		return Job{}, false
	}
	if job.State != JobStateRunning || !jobLeaseExpired(job, now, leaseTTL) {
		return Job{}, false
	}
	pollCtx, cancel := context.WithTimeout(ctx, staleJobPollRPCTimeout)
	defer cancel()
	raw, err := s.hub.CallDevice(pollCtx, userID, "job.poll", map[string]string{"jobId": job.JobID})
	if err == nil {
		var payload JobStatusPayload
		if json.Unmarshal(raw, &payload) == nil {
			if updated, applyErr := s.repo.ApplyJobStatus(context.WithoutCancel(ctx), userID, payload, leaseTTL, now); applyErr == nil {
				return updated, true
			}
		}
		return Job{}, false
	}
	if errors.Is(err, ErrJobNotFound) || errors.Is(err, ErrUnsupportedMethod) {
		return s.markJobFailed(ctx, job, "local-connector job record not found on device")
	}
	return Job{}, false
}

func (s *Service) normalizeJobFilter(ctx context.Context, userID string, filter JobListFilter) (JobListFilter, bool, error) {
	out := JobListFilter{
		DirectoryID:    strings.TrimSpace(filter.DirectoryID),
		ConversationID: strings.TrimSpace(filter.ConversationID),
		TurnID:         strings.TrimSpace(filter.TurnID),
		Limit:          normalizeJobLimit(filter.Limit),
	}
	if out.DirectoryID == "" {
		return out, true, nil
	}
	binding, err := s.repo.GetBinding(ctx, userID)
	if errors.Is(err, ErrNotFound) || (err == nil && binding.TokenHash == "") {
		return out, false, nil
	}
	if err != nil {
		return out, false, err
	}
	for _, dir := range binding.DispatchedDirectories {
		if dir.ID == out.DirectoryID || dir.Path == out.DirectoryID {
			out.DirectoryID = dir.ID
			return out, true, nil
		}
	}
	return out, false, ErrForbiddenDirectory
}

func normalizeJobLimit(limit int) int {
	if limit <= 0 {
		return defaultListJobsLimit
	}
	if limit > maxListJobsLimit {
		return maxListJobsLimit
	}
	return limit
}

func toWorkspaceJobEntry(job Job) WorkspaceJobEntry {
	return WorkspaceJobEntry{
		JobID:          job.JobID,
		WorkspaceID:    job.WorkspaceID,
		ConversationID: job.ConversationID,
		TurnID:         job.TurnID,
		DirectoryID:    job.DirectoryID,
		Command:        job.Command,
		Args:           cloneStrings(job.Args),
		State:          job.State,
		ExitCode:       job.ExitCode,
		StdoutTail:     job.StdoutTail,
		StderrTail:     job.StderrTail,
		ErrorMessage:   job.ErrorMessage,
		CreatedAt:      job.CreatedAt,
		UpdatedAt:      job.UpdatedAt,
	}
}
