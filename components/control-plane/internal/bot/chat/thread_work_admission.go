package workspaceagent

import (
	"context"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type ThreadWorkReceipt struct {
	ID       string
	Revision int64
}

type ThreadWorkBinding struct {
	WorkItemID           string
	OperationRevision    uint64
	ExecutionGeneration  uint64
	RequirementsRevision uint64
}

func ThreadWorkBindingFromContext(ctx context.Context) (ThreadWorkBinding, bool) {
	binding, ok := ctx.Value(dispatchTurnBindingKey{}).(dispatchTurnBinding)
	if !ok || binding.workItemID == "" {
		return ThreadWorkBinding{}, false
	}
	return ThreadWorkBinding{
		WorkItemID:           binding.workItemID,
		OperationRevision:    binding.revision,
		ExecutionGeneration:  binding.executionGeneration,
		RequirementsRevision: binding.requirementsRevision,
	}, true
}

// ThreadWorkAdmission 在发送 Runner 请求前登记执行义务；网络失败不能释放已登记槽位。
type ThreadWorkAdmission interface {
	AdmitThreadWork(context.Context, AcceptRequest, string, string) (context.Context, ThreadWorkReceipt, error)
	RecordThreadWorkAcceptance(context.Context, ThreadWorkReceipt, Acceptance, error) error
}

func (r *LocalConversationRepository) SetThreadWorkAdmission(admission ThreadWorkAdmission) error {
	if admission == nil {
		return ErrInvalid
	}
	r.threadWork = admission
	return nil
}

func (r *LocalConversationRepository) admitThreadWork(ctx context.Context, q AcceptRequest, source string) (context.Context, ThreadWorkReceipt, error) {
	if source == "" {
		return ctx, ThreadWorkReceipt{}, nil
	}
	if r.threadWork == nil {
		return ctx, ThreadWorkReceipt{}, ErrCapabilityUnavailable
	}
	return r.threadWork.AdmitThreadWork(ctx, q, source, q.Job.IdempotencyKey)
}

func (r *LocalConversationRepository) recordThreadWorkAcceptance(ctx context.Context, ticket ThreadWorkReceipt, accepted Acceptance, callErr error) error {
	if ticket.ID == "" {
		return nil
	}
	persisted, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return r.threadWork.RecordThreadWorkAcceptance(persisted, ticket, accepted, callErr)
}

func (r *LocalConversationRepository) WaitThreadTurnStopped(ctx context.Context, user, workspace, conversation, turn string) (api.TurnStopped, error) {
	var stopped api.TurnStopped
	err := r.call(ctx, user, api.Request{Operation: api.OperationTurnWaitStopped, WorkspaceID: workspace, ConversationID: conversation, TurnID: turn}, &stopped)
	return stopped, err
}

func (r *LocalConversationRepository) applyThreadRequestCapabilities(c Conversation, prepared *native.RunRequest) {
	if c.ThreadID != "" {
		prepared.MemberWaitEnabled = true
	}
}

func (r *LocalConversationRepository) GetThreadMemberWait(ctx context.Context, user, workspace, conversation, turn string) (api.ThreadMemberWait, error) {
	var wait api.ThreadMemberWait
	err := r.call(ctx, user, api.Request{Operation: api.OperationThreadWaitGet, WorkspaceID: workspace, ConversationID: conversation, TurnID: turn}, &wait)
	return wait, err
}
