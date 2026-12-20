package agentsservice

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/pollbackoff"
)

const agentsRecoveryKind = "agents"

type RecoveryOperation struct {
	CommandID          string `json:"commandId"`
	RunID              string `json:"runId"`
	Status             string `json:"status"`
	ExpectedGeneration uint64 `json:"expectedGeneration"`
	Failure            string `json:"failure,omitempty"`
}

func recoveryOperation(c recovery.Command) RecoveryOperation {
	return RecoveryOperation{CommandID: c.CommandID, RunID: c.RunID, Status: c.Status, ExpectedGeneration: c.ExpectedGeneration, Failure: c.Failure}
}
func runGeneration(run automation.Run) uint64 {
	if run.ExecutionGeneration == 0 {
		return 1
	}
	return run.ExecutionGeneration
}
func runEventID(run automation.Run, suffix string) string {
	id := run.ID
	if runGeneration(run) > 1 {
		id += ":generation:" + strconv.FormatUint(runGeneration(run), 10)
	}
	return id + ":" + suffix
}

// observableStatus 报告 Worker 返回的状态是否可以写入 Run 投影。
func observableStatus(status string) bool {
	switch status {
	case "running", automation.StatusWaiting, "canceling", "succeeded", "failed", "canceled":
		return true
	}
	return false
}

// mergeObservation 把 Worker 的观察写入 Run 投影。取消期间 Worker 不知道取消原因，
// 所以它报告的空 Failure 不覆盖 Control Plane 写入的原因（例如 approval_rejected）。
func mergeObservation(run *automation.Run, observed automation.Run) {
	if observed.Failure != "" || run.Status != "canceling" {
		run.Failure = observed.Failure
	}
	if !observed.UpdatedAt.IsZero() {
		run.UpdatedAt = observed.UpdatedAt
	}
	run.TraceVersion = observed.TraceVersion
	run.ActiveMillis = observed.ActiveMillis
	run.SuspendedAt = observed.SuspendedAt
	run.WaitExpiresAt = observed.WaitExpiresAt
	if observed.WaitRevision > run.WaitRevision {
		run.WaitRevision = observed.WaitRevision
	}
	run.Observations = observed.Observations
	run.Status, run.Nodes = observed.Status, observed.Nodes
	run.ExecutionGeneration = runGeneration(observed)
	run.RuntimeGeneration, run.WriterEpoch, run.Sequence, run.Recovery = observed.RuntimeGeneration, observed.WriterEpoch, observed.Sequence, observed.Recovery
}

// Recover 接受一个固定代次的恢复命令，不保存渲染后的环境/工具凭据。
// 相同 key 重试返回原操作；Worker 结果未知时操作保持 pending，由 Worker 继续核对。
func (s *Service) Recover(ctx context.Context, p iam.Principal, workspace, id, key string, expected uint64) (RecoveryOperation, error) {
	if !allowed(p, workspace, true) {
		return RecoveryOperation{}, ErrForbidden
	}
	if key == "" || len(key) > 200 || expected == 0 {
		return RecoveryOperation{}, ErrInvalid
	}
	if s.Recoveries == nil || s.Workers == nil {
		return RecoveryOperation{}, ErrUnavailable
	}
	run, err := s.Store.GetRun(ctx, workspace, id)
	if err != nil {
		return RecoveryOperation{}, err
	}
	if p.SubjectID != run.CreatedBy && !p.CanManageWorkspace(workspace) {
		return RecoveryOperation{}, ErrForbidden
	}
	payload, _ := json.Marshal(struct {
		Generation uint64 `json:"generation"`
	}{expected})
	command := recovery.Command{Key: recovery.Key{WorkspaceID: workspace, Kind: agentsRecoveryKind, RunID: id, CommandID: key}, ActorID: p.SubjectID, ExpectedGeneration: expected, Payload: payload}
	// 已接受的命令可在产品投影推进后读取同一回执；新命令必须针对当前终态。
	prior, readErr := s.Recoveries.Get(ctx, command.Key)
	if readErr != nil && !errors.Is(readErr, recovery.ErrNotFound) {
		return RecoveryOperation{}, readErr
	}
	if errors.Is(readErr, recovery.ErrNotFound) && (runGeneration(run) != expected || (run.Status != "failed" && run.Status != "canceled")) {
		return RecoveryOperation{}, ErrConflict
	}
	if readErr == nil && prior.Fingerprint != recovery.Fingerprint(p.SubjectID, payload) {
		return RecoveryOperation{}, ErrConflict
	}
	command, err = s.Recoveries.Accept(ctx, command)
	if errors.Is(err, recovery.ErrConflict) {
		return RecoveryOperation{}, ErrConflict
	}
	if err != nil {
		return RecoveryOperation{}, err
	}
	result, err := recovery.Execute(ctx, s.Recoveries, command.Key, s.applyRecovery)
	if result.CommandID != "" {
		command = result
	}
	if errors.Is(err, recovery.ErrRejected) {
		return recoveryOperation(command), recoveryFailure(command.Failure)
	}
	// 持久接受之后的传输故障不会撤销恢复意图；客户端可查询操作，后台会继续。
	return recoveryOperation(command), nil
}

func (s *Service) RecoveryStatus(ctx context.Context, p iam.Principal, workspace, id, key string) (RecoveryOperation, error) {
	if !allowed(p, workspace, false) {
		return RecoveryOperation{}, ErrForbidden
	}
	if s.Recoveries == nil {
		return RecoveryOperation{}, ErrUnavailable
	}
	c, err := s.Recoveries.Get(ctx, recovery.Key{WorkspaceID: workspace, Kind: agentsRecoveryKind, RunID: id, CommandID: key})
	if errors.Is(err, recovery.ErrNotFound) {
		return RecoveryOperation{}, ErrNotFound
	}
	return recoveryOperation(c), err
}

func recoveryFailure(code string) error {
	switch code {
	case "forbidden":
		return ErrForbidden
	case "invalid":
		return ErrInvalid
	case "not_found":
		return ErrNotFound
	default:
		return ErrConflict
	}
}
func recoveryRejection(err error) (recovery.Outcome, bool) {
	code := ""
	switch {
	case errors.Is(err, ErrForbidden), errors.Is(err, iam.ErrAuthenticationFailed):
		code = "forbidden"
	case errors.Is(err, ErrNotFound):
		code = "not_found"
	case errors.Is(err, ErrInvalid):
		code = "invalid"
	case errors.Is(err, ErrConflict):
		code = "conflict"
	}
	return recovery.Outcome{Failure: code}, code != ""
}

func (s *Service) applyRecovery(ctx context.Context, c recovery.Command) (recovery.Outcome, error) {
	run, err := s.recoverRun(ctx, c)
	if err != nil {
		if out, ok := recoveryRejection(err); ok {
			return out, nil
		}
		return recovery.Outcome{}, err
	}
	if err = s.Store.ApplyRecovery(ctx, run, c.ExpectedGeneration); err != nil {
		return recovery.Outcome{}, err
	}
	receipt, _ := json.Marshal(struct {
		Generation uint64 `json:"generation"`
	}{runGeneration(run)})
	return recovery.Outcome{Receipt: receipt}, nil
}

// recoverRun 复核授权后请 Worker 恢复，返回合并了 Worker 观察的 Run。
// 拒绝以 ErrForbidden、ErrConflict、ErrInvalid 或 ErrNotFound 返回。
func (s *Service) recoverRun(ctx context.Context, c recovery.Command) (automation.Run, error) {
	run, revision, err := s.authorizeRecovery(ctx, c)
	if err != nil {
		return run, err
	}
	waitResolutions, err := validateRecoveryWaitFence(run, c)
	if err != nil {
		return run, err
	}
	// 恢复只按 Run 冻结的来源和版本解析模型凭据；存量 Run 的新绑定由 ApplyRecovery 持久化。
	request, err := s.executionRequest(ctx, &run, revision)
	if err != nil {
		return run, err
	}
	request.ExpectedGeneration, request.CommandID = c.ExpectedGeneration, c.CommandID
	request.WaitResolutions = waitResolutions
	if request.Authorization, err = s.signAttempts(run, c.CommandID, c.ExpectedGeneration+1); err != nil {
		return run, err
	}
	if err = s.prepareExecutionCLI(ctx, run, &request); err != nil {
		return run, err
	}
	observed, err := s.recoverOnWorker(ctx, request)
	if err != nil {
		return run, err
	}
	if observed.ID != run.ID || observed.WorkspaceID != run.WorkspaceID || observed.Digest != run.Digest || runGeneration(observed) != c.ExpectedGeneration+1 {
		return run, ErrConflict
	}
	if !observableStatus(observed.Status) {
		return run, ErrInvalid
	}
	mergeObservation(&run, observed)
	applySuspensionState(&run, revision.Definition.Policy, time.Now().UTC())
	run.UpdatedAt = observed.UpdatedAt
	return run, nil
}

func validateRecoveryWaitFence(run automation.Run, c recovery.Command) ([]automation.ExternalWaitResolution, error) {
	if len(c.Payload) == 0 {
		return nil, nil
	}
	var payload recoveryPayload
	if err := json.Unmarshal(c.Payload, &payload); err != nil {
		return nil, ErrInvalid
	}
	if payload.WaitRevision > 0 && runGeneration(run) == c.ExpectedGeneration && run.WaitRevision != payload.WaitRevision {
		return nil, ErrConflict
	}
	return payload.WaitResolutions, nil
}

func (s *Service) reconcileRecoveries(ctx context.Context) bool {
	if s.Recoveries == nil || s.Workers == nil {
		return false
	}
	if legacy, ok := s.Store.(interface{ QueueLegacyWaits(context.Context) error }); ok {
		if err := legacy.QueueLegacyWaits(ctx); err != nil {
			return false
		}
	}

	commands, err := s.Recoveries.Pending(ctx, agentsRecoveryKind, 20)
	if err != nil || len(commands) == 0 {
		return false
	}
	for _, c := range commands {
		if ctx.Err() != nil {
			return true
		}
		_, _ = recovery.Execute(ctx, s.Recoveries, c.Key, s.applyRecovery)
	}
	return true
}

func (s *Service) recoveryWorker(ctx context.Context) {
	if s.Recoveries == nil || s.Workers == nil {
		return
	}
	backoff := pollbackoff.NewIdle(time.Second)
	for {
		if _, stopped := backoff.Wait(ctx, nil); stopped {
			return
		}
		if s.reconcileRecoveries(ctx) {
			backoff.Reset()
		}
	}
}
