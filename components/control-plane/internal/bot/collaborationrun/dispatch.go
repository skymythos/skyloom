package collaborationrun

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// DispatchExecution 固定账本中的原目标和根请求；执行适配器不能重新选择 owner、机器或 turn。
// Instruction 只在调用期间存在，不写入编排账本。
type DispatchExecution struct {
	Root        Root
	Delegation  Delegation
	Instruction string
}

type ExecutionStarter interface {
	StartDelegation(context.Context, identity.Principal, DispatchExecution) (ExecutionObservation, error)
}

type DispatchRequest struct {
	SourceTurnID                                                   string
	RootID, DelegationID, CoordinatorID, TargetSessionID, ReworkOf string
	Instruction                                                    string
}

const InitialObserveDelay = time.Second

type delegationObservationScheduler interface {
	ScheduleObservation(ctx context.Context, id string, fence int64, delay time.Duration, resetPolls bool, note string) error
}

func (s *Service) handoffToObserver(ctx context.Context, d Delegation) Delegation {
	scheduler, ok := s.repo.(delegationObservationScheduler)
	if !ok || !d.SlotHeld {
		return d
	}
	if err := scheduler.ScheduleObservation(ctx, d.ID, d.Fence, InitialObserveDelay, true, ""); err != nil {
		return d
	}
	if refreshed, err := s.repo.GetDelegation(ctx, d.ID); err == nil {
		return refreshed
	}
	return d
}

// Dispatch 是自动委派唯一的 Start 边界。先持久接纳，再取得一次性派发权；重放只读取账本。
// 网络错误、调用超时和失败回执不构成未执行证明，保留槽位交给原目标对账。
func (s *Service) Dispatch(ctx context.Context, principal identity.Principal, request DispatchRequest, starter ExecutionStarter) (Delegation, error) {
	instruction := strings.TrimSpace(request.Instruction)
	if isNil(starter) || instruction == "" || len(instruction) > 16000 {
		return Delegation{}, ErrInvalid
	}
	digest := sha256.Sum256([]byte(instruction))
	a, err := s.Admit(ctx, principal, AdmitRequest{SourceTurnID: request.SourceTurnID, RootID: request.RootID, DelegationID: request.DelegationID, CoordinatorID: request.CoordinatorID, TargetSessionID: request.TargetSessionID, ReworkOf: request.ReworkOf, InputSHA256: hex.EncodeToString(digest[:])})
	if err != nil {
		return Delegation{}, err
	}
	if a.Replayed {
		return a.Delegation, nil
	}
	d, err := s.BeginDispatch(ctx, a.Delegation.ID, a.Delegation.Fence)
	if err != nil {
		return d, err
	}
	root, err := s.repo.GetRoot(ctx, d.RootID)
	if err != nil {
		return d, err
	}
	observed, startErr := starter.StartDelegation(ctx, principal, DispatchExecution{Root: root, Delegation: d, Instruction: instruction})
	// 请求断开不能吞掉已发生的 Start 结果；写回仍有严格的数据库租约 fence。
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if startErr != nil {
		unknown, markErr := s.repo.MarkUnknown(writeCtx, d.ID, d.Fence, "start_unavailable")
		if markErr != nil {
			return d, errors.Join(startErr, markErr)
		}
		return s.handoffToObserver(writeCtx, unknown), startErr
	}
	switch observed.Phase {
	case PhaseRunning:
		accepted, acceptErr := s.MarkAccepted(writeCtx, d.ID, d.Fence, observed.ExecutionID)
		if acceptErr != nil {
			return accepted, acceptErr
		}
		return s.handoffToObserver(writeCtx, accepted), nil
	case PhaseWaitingInput:
		waiting, waitErr := s.SetWaitingInput(writeCtx, d.ID, d.Fence, observed.ExecutionID)
		if waitErr != nil {
			return waiting, waitErr
		}
		return s.handoffToObserver(writeCtx, waiting), nil
	case PhaseTerminal:
		if observed.Terminal != nil && observed.Terminal.validate() == nil && observed.Terminal.ExecutionID != "" && observed.Terminal.ExecutionID == observed.ExecutionID {
			if _, err := s.Complete(writeCtx, d.ID, d.Fence, *observed.Terminal); err != nil {
				return d, err
			}
			return s.repo.GetDelegation(writeCtx, d.ID)
		}
	}
	unknown, err := s.repo.MarkUnknown(writeCtx, d.ID, d.Fence, "start_receipt_unverifiable")
	if err != nil {
		return unknown, errors.Join(ErrExecutionUnverifiable, err)
	}
	return s.handoffToObserver(writeCtx, unknown), ErrExecutionUnverifiable
}
