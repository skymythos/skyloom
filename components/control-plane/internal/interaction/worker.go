package interaction

import (
	"context"
	"errors"
	"time"
)

const operationLease = time.Minute
const sourceCallTimeout = 10 * time.Second

// ProcessOne 处理一个持久意图；返回 false 表示当前无工作。外部调度负责有界并发。
// 每次来源调用单独限时，总时长小于租约；调用方取消后留给新 worker 核对。
func (s *Service) ProcessOne(ctx context.Context) (bool, error) {
	op, err := s.store.Claim(ctx, operationLease)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	source, ok := s.sources[op.SourceKind]
	if !ok {
		return true, s.deferOperation(ctx, op, "source_unavailable")
	}
	if op.CanonicalVersion != 1 || op.SchemaVersion <= 0 {
		return true, s.deferOperation(ctx, op, "unsupported_schema")
	}
	if op.DispatchPhase == MayHaveBeenSent {
		lookupCtx, cancel := context.WithTimeout(ctx, sourceCallTimeout)
		found, lookupErr := source.Lookup(lookupCtx, op)
		cancel()
		if lookupErr != nil {
			return true, s.deferOperation(ctx, op, "lookup_unavailable")
		}
		switch found.State {
		case OutcomeConfirmed, OutcomeRejected:
			expected := Confirmed
			if found.State == OutcomeRejected {
				expected = Rejected
			}
			if found.Resolution.State != expected || !validResolution(found.Resolution) {
				return true, s.deferOperation(ctx, op, "invalid_source_receipt")
			}
			return true, s.finishResult(ctx, source, op, found.Resolution)
		case OutcomeNotFound:
			if !found.ReplaySafe {
				return true, s.deferOperation(ctx, op, "outcome_unconfirmed")
			}
		default:
			// processing / unknown / 未识别协议不授予重放权。
			return true, s.deferOperation(ctx, op, "outcome_unconfirmed")
		}
	}
	authCtx, cancel := context.WithTimeout(ctx, sourceCallTimeout)
	err = source.Authorize(authCtx, op)
	cancel()
	if err != nil {
		if errors.Is(err, ErrForbidden) && op.DispatchPhase == Unattempted {
			return true, s.store.Finish(ctx, op, Resolution{State: Rejected, FailureCode: "forbidden"})
		}
		// 已可能发送后撤权，只读核对原命令，不能宣称未发生。
		return true, s.deferOperation(ctx, op, "authorization_unavailable")
	}
	op, err = s.store.MarkDispatched(ctx, op)
	if err != nil {
		return true, err
	}
	applyCtx, cancel := context.WithTimeout(ctx, sourceCallTimeout)
	result, applyErr := source.Apply(applyCtx, op)
	cancel()
	if applyErr != nil {
		return true, s.deferOperation(ctx, op, "outcome_unconfirmed")
	}
	if !validResolution(result) {
		return true, s.deferOperation(ctx, op, "invalid_source_receipt")
	}
	return true, s.finishResult(ctx, source, op, result)
}

func (s *Service) deferOperation(ctx context.Context, op Operation, code string) error {
	delay := time.Second
	switch {
	case op.Attempts >= 20:
		delay = 5 * time.Minute
	case op.Attempts >= 5:
		delay = time.Minute
	case op.Attempts >= 4:
		delay = 30 * time.Second
	case op.Attempts >= 3:
		delay = 10 * time.Second
	case op.Attempts >= 2:
		delay = 3 * time.Second
	}
	return s.store.Defer(ctx, op, code, delay)
}

func (s *Service) finishResult(ctx context.Context, source Source, op Operation, result Resolution) error {
	if result.State == Confirmed {
		if reconciler, ok := source.(ResultReconciler); ok {
			repairCtx, cancel := context.WithTimeout(ctx, sourceCallTimeout)
			err := reconciler.ReconcileResult(repairCtx, op, result)
			cancel()
			if err != nil {
				return s.deferOperation(ctx, op, "result_reconciliation_pending")
			}
		}
	}
	return s.store.Finish(ctx, op, result)
}
