package botchannel

import "context"

// OperationProgressBackend 让持久操作复用 Engine 的原回复流；普通操作仍走 OperationBackend。
type OperationProgressBackend interface {
	AdvanceOperationProgress(context.Context, Actor, Session, Execution, Input) (Result, error)
}

func (engine *Engine) advanceOperationProgress(ctx context.Context, job Job, actor Actor, session Session, fallback OperationBackend) (Result, error) {
	backend, ok := engine.backend.(OperationProgressBackend)
	if !ok || job.Execution.Kind != AssistantReportOperation || session.AssistantTurn == nil {
		return fallback.AdvanceOperation(ctx, actor, session, *job.Execution)
	}
	turn := session.AssistantTurn
	input := Input{IdempotencyKey: turn.RequestID, ReplyID: turn.ReplyID, Text: turn.OriginalText}
	if err := engine.prepareProgress(ctx, job, session, &input); err != nil {
		return Result{}, err
	}
	return backend.AdvanceOperationProgress(ctx, actor, session, *job.Execution, input)
}
