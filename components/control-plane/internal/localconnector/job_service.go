package localconnector

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

func (s *Service) effectiveJobLeaseTTL() time.Duration {
	if s.jobLeaseTTL > 0 {
		return s.jobLeaseTTL
	}
	return defaultJobLeaseTTL
}

func (s *Service) effectiveJobPollInterval() time.Duration {
	if s.jobPollInterval > 0 {
		return s.jobPollInterval
	}
	return defaultJobPollInterval
}

func (s *Service) effectiveJobRPCTimeout() time.Duration {
	if s.jobRPCTimeout > 0 {
		return s.jobRPCTimeout
	}
	return defaultJobRPCTimeout
}

func (s *Service) trackActiveJob(jobID string) func() {
	s.activeJobsMu.Lock()
	if s.activeJobs == nil {
		s.activeJobs = map[string]int{}
	}
	s.activeJobs[jobID]++
	s.activeJobsMu.Unlock()
	return func() {
		s.activeJobsMu.Lock()
		if n := s.activeJobs[jobID]; n <= 1 {
			delete(s.activeJobs, jobID)
		} else {
			s.activeJobs[jobID] = n - 1
		}
		s.activeJobsMu.Unlock()
	}
}

func (s *Service) hasActiveWaiter(jobID string) bool {
	s.activeJobsMu.Lock()
	defer s.activeJobsMu.Unlock()
	return s.activeJobs[jobID] > 0
}

// HandleDeviceJobUpdate 处理本机守护进程主动推送的作业心跳与终态变更。
func (s *Service) HandleDeviceJobUpdate(ctx context.Context, userID string, payload JobStatusPayload) error {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(payload.JobID) == "" {
		return ErrInvalid
	}
	_, err := s.repo.ApplyJobStatus(ctx, userID, payload, s.effectiveJobLeaseTTL(), s.now())
	if errors.Is(err, ErrJobNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	s.hub.NotifyUser(userID)
	return nil
}

// HandleDeviceJobSync 处理本机重连后上报的在跑与近期终态作业账本对账。
func (s *Service) HandleDeviceJobSync(ctx context.Context, userID string, payloads []JobStatusPayload) error {
	if strings.TrimSpace(userID) == "" {
		return ErrInvalid
	}
	leaseTTL := s.effectiveJobLeaseTTL()
	now := s.now()
	reported := make(map[string]struct{}, len(payloads))
	for _, payload := range payloads {
		if strings.TrimSpace(payload.JobID) == "" {
			continue
		}
		reported[payload.JobID] = struct{}{}
		_, _ = s.repo.ApplyJobStatus(ctx, userID, payload, leaseTTL, now)
	}
	s.reconcileMissingJobsOnSync(ctx, userID, reported, leaseTTL, now)
	s.hub.NotifyUser(userID)
	return nil
}

func jobLeaseExpired(job Job, now time.Time, leaseTTL time.Duration) bool {
	if job.LeaseUntil != nil {
		return !now.Before(*job.LeaseUntil)
	}
	return leaseTTL > 0 && now.Sub(job.UpdatedAt) >= leaseTTL
}

func (s *Service) markJobFailed(ctx context.Context, current Job, message string) (Job, bool) {
	updated, err := s.repo.ApplyJobStatus(context.WithoutCancel(ctx), current.UserID, JobStatusPayload{
		JobID:        current.JobID,
		WorkspaceID:  current.DirectoryID,
		Command:      current.Command,
		ArgsSHA256:   current.ArgsSHA256,
		State:        JobStateFailed,
		ExitCode:     -1,
		StdoutTail:   current.StdoutTail,
		StderrTail:   current.StderrTail,
		ErrorMessage: message,
	}, s.effectiveJobLeaseTTL(), s.now())
	if err != nil {
		return Job{}, false
	}
	return updated, true
}

func (s *Service) reconcileMissingJobsOnSync(ctx context.Context, userID string, reported map[string]struct{}, leaseTTL time.Duration, now time.Time) {
	jobs, err := s.repo.ListJobs(ctx, userID, JobListFilter{Limit: maxListJobsLimit})
	if err != nil {
		return
	}
	for _, job := range jobs {
		if job.State != JobStateRunning || s.hasActiveWaiter(job.JobID) {
			continue
		}
		if _, ok := reported[job.JobID]; ok || !jobLeaseExpired(job, now, leaseTTL) {
			continue
		}
		_, _ = s.markJobFailed(ctx, job, "local-connector job no longer active on reconnected device")
	}
}

// ExecuteJob 在本机持久作业账本上启动、等待重连或幂等重附着指定命令直到收敛。
func (s *Service) ExecuteJob(ctx context.Context, req ExecuteJobRequest) (JobResult, error) {
	if err := validateExecuteJobRequest(req); err != nil {
		return JobResult{}, err
	}
	job, err := s.prepareOrAttachJob(ctx, req)
	if err != nil {
		return JobResult{}, err
	}
	if IsTerminalJobState(job.State) {
		return jobOutcomeToResult(job)
	}
	return s.driveJobUntilTerminal(ctx, req, job.JobID)
}

func validateExecuteJobRequest(req ExecuteJobRequest) error {
	if strings.TrimSpace(req.UserID) == "" || strings.TrimSpace(req.TurnID) == "" ||
		strings.TrimSpace(req.DirectoryID) == "" || strings.TrimSpace(req.Command) == "" {
		return ErrInvalid
	}
	return nil
}

func (s *Service) authorizeJobAccess(ctx context.Context, userID, directoryID string) error {
	if s.currentTier(ctx, userID) == TierWorkstation {
		return ErrWorkstationMutuallyExcl
	}
	binding, err := s.repo.GetBinding(ctx, userID)
	if errors.Is(err, ErrNotFound) || (err == nil && binding.TokenHash == "") {
		return ErrOffline
	}
	if err != nil {
		return err
	}
	for _, dir := range binding.DispatchedDirectories {
		if dir.ID == directoryID || dir.Path == directoryID {
			return nil
		}
	}
	return ErrForbiddenDirectory
}

func (s *Service) prepareOrAttachJob(ctx context.Context, req ExecuteJobRequest) (Job, error) {
	if err := s.authorizeJobAccess(ctx, req.UserID, req.DirectoryID); err != nil {
		return Job{}, err
	}
	argsSHA := ComputeJobArgsSHA256(req.DirectoryID, req.Command, req.Args)
	jobID := s.resolveJobID(ctx, req, argsSHA)
	now := s.now()
	initialState := JobStateWaitingOnline
	var leaseUntil *time.Time
	if s.hub.IsOnline(req.UserID) {
		initialState = JobStateRunning
		exp := now.Add(s.effectiveJobLeaseTTL())
		leaseUntil = &exp
	}
	return s.repo.CreateOrAttachJob(ctx, Job{
		JobID:          jobID,
		UserID:         req.UserID,
		WorkspaceID:    req.WorkspaceID,
		ConversationID: req.ConversationID,
		TurnID:         req.TurnID,
		DirectoryID:    req.DirectoryID,
		Command:        req.Command,
		Args:           cloneStrings(req.Args),
		ArgsSHA256:     argsSHA,
		State:          initialState,
		LeaseUntil:     leaseUntil,
	}, now)
}

func (s *Service) resolveJobID(ctx context.Context, req ExecuteJobRequest, argsSHA string) string {
	jobID := ComputeJobID(req.UserID, req.TurnID, req.SourceCallID, argsSHA)
	if strings.TrimSpace(req.SourceCallID) != "" {
		return jobID
	}
	if _, err := s.repo.GetJob(ctx, req.UserID, jobID); err == nil {
		return jobID
	}
	if active, err := s.repo.FindActiveJob(ctx, req.UserID, req.TurnID, req.DirectoryID, req.Command, argsSHA); err == nil && !s.hasActiveWaiter(active.JobID) {
		return active.JobID
	}
	return jobID
}

func (s *Service) driveJobUntilTerminal(ctx context.Context, req ExecuteJobRequest, jobID string) (JobResult, error) {
	untrack := s.trackActiveJob(jobID)
	defer untrack()
	notifyCh, unsub := s.hub.SubscribeUser(req.UserID)
	defer unsub()

	startedOnConn := false
	for {
		res, done, err := s.stepJobExecution(ctx, req, jobID, &startedOnConn, notifyCh)
		if err != nil {
			s.handleExecuteJobContextDone(ctx, req, jobID, startedOnConn, err)
			return JobResult{}, err
		}
		if done {
			return res, nil
		}
	}
}

func (s *Service) stepJobExecution(ctx context.Context, req ExecuteJobRequest, jobID string, startedOnConn *bool, notifyCh <-chan struct{}) (JobResult, bool, error) {
	if ctx.Err() != nil {
		return JobResult{}, false, ctx.Err()
	}
	if turnCanceled(ctx) {
		return JobResult{}, false, context.Canceled
	}
	if err := s.authorizeJobAccess(ctx, req.UserID, req.DirectoryID); err != nil {
		s.cancelDeviceJobBestEffort(ctx, req.UserID, jobID, "authorization revoked")
		return JobResult{}, false, err
	}
	current, err := s.repo.GetJob(ctx, req.UserID, jobID)
	if err != nil {
		return JobResult{}, false, err
	}
	if IsTerminalJobState(current.State) {
		res, outErr := jobOutcomeToResult(current)
		return res, outErr == nil, outErr
	}
	if !s.hub.IsOnline(req.UserID) {
		*startedOnConn = false
		return s.waitForJobWakeup(ctx, notifyCh)
	}
	if !*startedOnConn || current.State == JobStateWaitingOnline {
		return s.dispatchStartOrAttach(ctx, current, startedOnConn)
	}
	return s.waitOrPollRunningJob(ctx, current, startedOnConn, notifyCh)
}

func (s *Service) waitForJobWakeup(ctx context.Context, notifyCh <-chan struct{}) (JobResult, bool, error) {
	select {
	case <-notifyCh:
		return JobResult{}, false, nil
	case <-turnDoneChannel(ctx):
		return JobResult{}, false, context.Canceled
	case <-ctx.Done():
		return JobResult{}, false, ctx.Err()
	}
}

func (s *Service) waitOrPollRunningJob(ctx context.Context, current Job, startedOnConn *bool, notifyCh <-chan struct{}) (JobResult, bool, error) {
	timer := time.NewTimer(s.effectiveJobPollInterval())
	defer timer.Stop()
	select {
	case <-notifyCh:
		return JobResult{}, false, nil
	case <-timer.C:
		return s.pollDeviceJob(ctx, current, startedOnConn)
	case <-turnDoneChannel(ctx):
		return JobResult{}, false, context.Canceled
	case <-ctx.Done():
		return JobResult{}, false, ctx.Err()
	}
}

func (s *Service) dispatchStartOrAttach(ctx context.Context, current Job, startedOnConn *bool) (JobResult, bool, error) {
	rpcCtx, cancel := context.WithTimeout(ctx, s.effectiveJobRPCTimeout())
	defer cancel()
	attachOnly := current.State == JobStateRunning && current.Revision > 1
	raw, err := s.hub.CallDevice(rpcCtx, current.UserID, "job.start", map[string]any{
		"jobId":       current.JobID,
		"workspaceId": current.DirectoryID,
		"command":     current.Command,
		"args":        cloneStrings(current.Args),
		"argsSha256":  current.ArgsSHA256,
		"attachOnly":  attachOnly,
	})
	if errors.Is(err, ErrUnsupportedMethod) {
		if attachOnly {
			return s.failUnsupportedReattach(ctx, current, err)
		}
		return s.fallbackLegacyProcExec(ctx, current, startedOnConn)
	}
	return s.applyDeviceJobRPCReply(ctx, current, raw, err, startedOnConn)
}

func (s *Service) failUnsupportedReattach(ctx context.Context, current Job, cause error) (JobResult, bool, error) {
	_, _ = s.repo.ApplyJobStatus(context.WithoutCancel(ctx), current.UserID, JobStatusPayload{
		JobID: current.JobID, WorkspaceID: current.DirectoryID, Command: current.Command,
		ArgsSHA256: current.ArgsSHA256, State: JobStateFailed, ExitCode: -1,
		ErrorMessage: "local-connector client does not support durable job reattachment",
	}, s.effectiveJobLeaseTTL(), s.now())
	return JobResult{}, false, cause
}

func (s *Service) fallbackLegacyProcExec(ctx context.Context, current Job, startedOnConn *bool) (JobResult, bool, error) {
	raw, err := s.hub.CallDevice(ctx, current.UserID, "proc.exec", map[string]any{
		"workspaceId": current.DirectoryID,
		"command":     current.Command,
		"args":        cloneStrings(current.Args),
	})
	if err != nil {
		if payload, ok := legacyExecFailurePayload(current, err); ok {
			return s.applyLegacyProcPayload(ctx, current, payload, startedOnConn)
		}
		return s.classifyJobRPCReplyError(ctx, current, err, startedOnConn)
	}
	var out struct {
		ExitCode int    `json:"exitCode"`
		Stdout   string `json:"stdout"`
		Stderr   string `json:"stderr"`
	}
	if json.Unmarshal(raw, &out) != nil {
		return JobResult{}, false, ErrUnavailable
	}
	state := JobStateSucceeded
	if out.ExitCode != 0 {
		state = JobStateFailed
	}
	return s.applyLegacyProcPayload(ctx, current, JobStatusPayload{
		JobID: current.JobID, WorkspaceID: current.DirectoryID, Command: current.Command,
		ArgsSHA256: current.ArgsSHA256, State: state, ExitCode: out.ExitCode,
		StdoutTail: out.Stdout, StderrTail: out.Stderr,
	}, startedOnConn)
}

func (s *Service) applyLegacyProcPayload(ctx context.Context, current Job, payload JobStatusPayload, startedOnConn *bool) (JobResult, bool, error) {
	updated, err := s.repo.ApplyJobStatus(context.WithoutCancel(ctx), current.UserID, payload, s.effectiveJobLeaseTTL(), s.now())
	if err != nil {
		return JobResult{}, false, err
	}
	*startedOnConn = true
	res, outErr := jobOutcomeToResult(updated)
	return res, outErr == nil, outErr
}

func legacyExecFailurePayload(current Job, rpcErr error) (JobStatusPayload, bool) {
	devErr, ok := errors.AsType[*RPCError](rpcErr)
	if !ok || devErr.Code != "failed" {
		return JobStatusPayload{}, false
	}
	lower := strings.ToLower(devErr.Message)
	exitCode := 0
	switch {
	case strings.Contains(lower, "executable file not found"), strings.Contains(lower, "no such file or directory"):
		exitCode = 127
	case strings.Contains(lower, "permission denied"):
		exitCode = 126
	default:
		return JobStatusPayload{}, false
	}
	return JobStatusPayload{
		JobID: current.JobID, WorkspaceID: current.DirectoryID, Command: current.Command,
		ArgsSHA256: current.ArgsSHA256, State: JobStateFailed, ExitCode: exitCode,
		StderrTail: devErr.Message + "\n",
	}, true
}

func (s *Service) pollDeviceJob(ctx context.Context, current Job, startedOnConn *bool) (JobResult, bool, error) {
	rpcCtx, cancel := context.WithTimeout(ctx, s.effectiveJobRPCTimeout())
	defer cancel()
	raw, err := s.hub.CallDevice(rpcCtx, current.UserID, "job.poll", map[string]string{"jobId": current.JobID})
	return s.applyDeviceJobRPCReply(ctx, current, raw, err, startedOnConn)
}

func (s *Service) applyDeviceJobRPCReply(ctx context.Context, current Job, raw json.RawMessage, rpcErr error, startedOnConn *bool) (JobResult, bool, error) {
	if rpcErr != nil {
		return s.classifyJobRPCReplyError(ctx, current, rpcErr, startedOnConn)
	}
	var payload JobStatusPayload
	if json.Unmarshal(raw, &payload) != nil {
		return JobResult{}, false, ErrUnavailable
	}
	updated, err := s.repo.ApplyJobStatus(context.WithoutCancel(ctx), current.UserID, payload, s.effectiveJobLeaseTTL(), s.now())
	if err != nil {
		return JobResult{}, false, err
	}
	*startedOnConn = true
	if IsTerminalJobState(updated.State) {
		res, outErr := jobOutcomeToResult(updated)
		return res, outErr == nil, outErr
	}
	return JobResult{}, false, nil
}

func (s *Service) classifyJobRPCReplyError(ctx context.Context, current Job, rpcErr error, startedOnConn *bool) (JobResult, bool, error) {
	if errors.Is(rpcErr, ErrOffline) || errors.Is(rpcErr, context.DeadlineExceeded) && ctx.Err() == nil {
		*startedOnConn = false
		return JobResult{}, false, nil
	}
	if errors.Is(rpcErr, ErrJobNotFound) {
		updated, err := s.repo.ApplyJobStatus(context.WithoutCancel(ctx), current.UserID, JobStatusPayload{
			JobID: current.JobID, WorkspaceID: current.DirectoryID, Command: current.Command,
			ArgsSHA256: current.ArgsSHA256, State: JobStateFailed, ExitCode: -1,
			ErrorMessage: "local-connector job record not found on device",
		}, s.effectiveJobLeaseTTL(), s.now())
		if err != nil {
			return JobResult{}, false, err
		}
		res, outErr := jobOutcomeToResult(updated)
		return res, outErr == nil, outErr
	}
	return JobResult{}, false, rpcErr
}

func (s *Service) handleExecuteJobContextDone(ctx context.Context, req ExecuteJobRequest, jobID string, startedOnConn bool, stepErr error) {
	if turnCanceled(ctx) {
		s.cancelDeviceJobBestEffort(ctx, req.UserID, jobID, "cancelled by turn shutdown")
		return
	}
	// 命令在设备端尚未启动或恢复附着即遭遇不可恢复错误时，避免将 running 记录永久挂起。
	if startedOnConn || errors.Is(stepErr, context.Canceled) || errors.Is(stepErr, context.DeadlineExceeded) {
		return
	}
	if current, err := s.repo.GetJob(context.WithoutCancel(ctx), req.UserID, jobID); err == nil && !IsTerminalJobState(current.State) {
		_, _ = s.markJobFailed(ctx, current, stepErr.Error())
	}
}

func (s *Service) cancelDeviceJobBestEffort(ctx context.Context, userID, jobID, reason string) {
	bgCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if s.hub.IsOnline(userID) {
		_, _ = s.hub.CallDevice(bgCtx, userID, "job.cancel", map[string]string{"jobId": jobID})
	}
	if current, err := s.repo.GetJob(bgCtx, userID, jobID); err == nil && !IsTerminalJobState(current.State) {
		_, _ = s.repo.ApplyJobStatus(bgCtx, userID, JobStatusPayload{
			JobID: current.JobID, WorkspaceID: current.DirectoryID, Command: current.Command,
			ArgsSHA256: current.ArgsSHA256, State: JobStateCancelled, ExitCode: -1, ErrorMessage: reason,
		}, s.effectiveJobLeaseTTL(), s.now())
	}
}

func jobOutcomeToResult(job Job) (JobResult, error) {
	switch job.State {
	case JobStateSucceeded:
		return JobResult{JobID: job.JobID, ExitCode: job.ExitCode, Stdout: job.StdoutTail, Stderr: job.StderrTail}, nil
	case JobStateFailed:
		if strings.TrimSpace(job.ErrorMessage) != "" {
			return JobResult{}, errors.New(job.ErrorMessage)
		}
		return JobResult{JobID: job.JobID, ExitCode: job.ExitCode, Stdout: job.StdoutTail, Stderr: job.StderrTail}, nil
	case JobStateCancelled:
		if strings.TrimSpace(job.ErrorMessage) != "" {
			return JobResult{}, errors.New(job.ErrorMessage)
		}
		return JobResult{}, context.Canceled
	default:
		return JobResult{}, ErrUnavailable
	}
}
