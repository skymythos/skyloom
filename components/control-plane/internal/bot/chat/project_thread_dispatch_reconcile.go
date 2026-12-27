package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// ReconcileProjectDispatches 领取一个持久动作并推进一个阶段；调用方负责生命周期、限流和重试节奏。
// 领取后崩溃只留下有限租约；新 worker 先查稳定身份，再决定是否重发，不把超时当作未受理。
func (a *Application) ReconcileProjectDispatches(ctx context.Context) error {
	if a == nil || a.dispatches == nil || a.dispatchPrincipals == nil {
		return ErrCapabilityUnavailable
	}
	record, err := a.dispatches.ClaimDispatch(ctx, time.Now().UTC(), 150*time.Second)
	if err != nil {
		return err
	}
	revision, fence := record.Operation.Revision, record.Fence
	callCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	callCtx = environment.WithMachine(callCtx, record.MachineID)
	if record.Target.OwnerID != "" {
		callCtx = environment.WithRuntimeConstraint(callCtx, record.Target)
	}
	err = a.runClaimedDispatch(callCtx, &record)
	dispatchRetry(&record, err)
	// RPC 超时后仍尝试提交结果不明的事实；若租约已失效，CAS 拒绝旧协调者写回。
	saveCtx, saveCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer saveCancel()
	_, saveErr := a.dispatches.SaveDispatch(saveCtx, record, revision, fence, true)
	return errors.Join(err, saveErr)
}
func (a *Application) advanceProjectDispatch(ctx context.Context, p iam.Principal, r *dispatchRecord) error {
	// 当前主体已由 runClaimedDispatch 授权；尚无提交的取消只关闭持久意图，
	// 不依赖旧主会话代次或来源仍存在，也不授予任何 Runner 执行权限。
	if r.Operation.CancelRequested && r.Submission == nil {
		return a.cancelProjectDispatchExecution(ctx, p, r)
	}
	q := r.Operation.ProjectThreadDispatchRequest
	q.SourceTurnID = r.SourceTurn
	source, scope, err := a.dispatchParent(ctx, p, q)
	if err != nil {
		return err
	}
	if scope.conversation.EnvironmentGeneration != r.EnvironmentGeneration {
		return ErrForbidden
	}
	if r.Operation.CancelRequested {
		return a.cancelProjectDispatchExecution(ctx, p, r)
	}
	if r.Operation.Phase == "accepted" {
		return a.settleProjectDispatch(ctx, p, r)
	}
	return a.admitProjectDispatch(ctx, p, r, source, scope)
}
func (a *Application) admitProjectDispatch(ctx context.Context, p iam.Principal, r *dispatchRecord, source Turn, scope projectThreadScope) error {
	found, err := a.recoverPendingProjectDispatch(ctx, p, r)
	if err != nil || found {
		return err
	}
	if scope.project.Archived {
		return ErrForbidden
	}
	if err := a.authorizeDispatchAdvance(ctx, p, r, source); err != nil {
		return err
	}
	if r.Operation.Phase == "awaiting_approval" {
		return nil
	}
	ready, err := a.dispatchPredecessorsReady(ctx, p, r)
	if err != nil || !ready {
		return err
	}
	ready, err = a.dispatchDependenciesReady(ctx, p, r)
	if err != nil || !ready {
		return err
	}
	return a.proceedProjectDispatch(ctx, p, r, source, scope)
}

func (a *Application) recoverPendingProjectDispatch(ctx context.Context, p iam.Principal, r *dispatchRecord) (bool, error) {
	resume := r.Operation.Phase
	if resume == "pending_capacity" && r.ResumePhase != "" {
		resume = r.ResumePhase
	}
	if dispatchAdmissionPending(resume) {
		return a.recoverDispatchAcceptance(ctx, p, r)
	}
	return false, nil
}

// proceedProjectDispatch 保留准入顺序：依赖通过后先查容量，再恢复被等待挂起的阶段。
func (a *Application) proceedProjectDispatch(ctx context.Context, p iam.Principal, r *dispatchRecord, source Turn, scope projectThreadScope) error {
	available, err := a.dispatchCapacityAvailable(ctx, p, r.Operation)
	if err != nil {
		return err
	}
	if !available {
		waitForDispatchCapacity(r)
		return nil
	}
	if r.ResumePhase != "" && r.Operation.Phase == "pending_capacity" {
		r.Operation.Phase, r.ResumePhase = r.ResumePhase, ""
	}
	if r.Operation.FailureCode == "capacity_waiting" {
		r.Operation.FailureCode, r.Operation.FailureMessage = "", ""
	}
	switch r.Operation.Phase {
	case "submitting", "admission_unknown":
		return a.submitProjectDispatch(ctx, p, r)
	case "thread_ready":
		return a.prepareDispatchSubmission(ctx, p, r, source, scope)
	default:
		return a.prepareDispatchThread(ctx, p, r, source, scope)
	}
}

func waitForDispatchCapacity(r *dispatchRecord) {
	if r.Operation.Phase != "pending_capacity" {
		r.ResumePhase = r.Operation.Phase
	}
	r.Operation.Phase = "pending_capacity"
	r.Operation.FailureCode = "capacity_waiting"
	r.Operation.FailureMessage = "执行资源已满，等待空闲容量"
}
func (a *Application) authorizeDispatchAdvance(ctx context.Context, p iam.Principal, r *dispatchRecord, source Turn) error {
	if normalizedWorkMode(source.WorkMode) == WorkModePlan {
		return ErrForbidden
	}
	current, err := a.turns.GetConversation(ctx, p.SubjectID, r.Operation.WorkspaceID, r.Operation.ParentConversationID)
	if err != nil {
		return err
	}
	if len(current.Turns) > 0 && normalizedWorkMode(current.Turns[len(current.Turns)-1].WorkMode) == WorkModePlan {
		return ErrForbidden
	}
	settings, err := a.dispatchActionSettings(ctx, p, r.Operation.ProjectThreadDispatchRequest)
	if err != nil {
		return err
	}
	o := &r.Operation
	if settings.EffectiveMode == ActionModeConfirmEach && (o.ApprovedRevision != o.OperationRevision || o.ApprovedSHA256 != o.RequestSHA256) {
		o.Phase = "awaiting_approval"
	}
	return nil
}
func (a *Application) prepareDispatchThread(ctx context.Context, p iam.Principal, r *dispatchRecord, source Turn, scope projectThreadScope) error {
	o := &r.Operation
	o.Phase = "preparing_thread"
	thread, err := a.loadProjectThread(ctx, p, o.WorkspaceID, o.ProjectID, o.ThreadID)
	if errors.Is(err, ErrNotFound) && o.ExistingThreadID == "" {
		if scopeErr := validateDispatchRepositoryScope(scope.project, o.Repositories); scopeErr != nil {
			return scopeErr
		}
	}
	if o.ExistingThreadID != "" {
		thread, err = a.ownedProjectThread(ctx, p, source, scope, o.ThreadID)
	} else if errors.Is(err, ErrNotFound) || err == nil && thread.State == api.ThreadFailed {
		thread, err = a.createDispatchThread(ctx, p, *r)
	}
	if err != nil {
		return err
	}
	if thread.ID != o.ThreadID || thread.ParentConversationID != o.ParentConversationID || thread.State != api.ThreadActive || thread.Archived {
		return ErrConflict
	}
	o.Phase = "thread_ready"
	o.FailureCode = ""
	o.FailureMessage = ""
	return nil
}
func (a *Application) createDispatchThread(ctx context.Context, p iam.Principal, r dispatchRecord) (api.Thread, error) {
	o := r.Operation
	upstreams, err := a.resolveUpstreamDeliveries(ctx, p, o)
	if err != nil {
		return api.Thread{}, err
	}
	value := api.ThreadCreate{SourceMessageID: r.SourceMessageID, ParentConversationID: o.ParentConversationID, Title: o.Title, Objective: o.Objective, Repositories: o.Repositories, UpstreamDeliveries: upstreams, RuntimeID: o.RuntimeID, ModelRef: o.ModelRef}
	raw, err := a.ProjectOperation(ctx, p, api.Request{Operation: "project.thread.create", WorkspaceID: o.WorkspaceID, ProjectID: o.ProjectID, ConversationID: o.ThreadID, IdempotencyKey: "dispatch-create-" + dispatchWorkKey(o), Value: dispatchPayload(value)})
	var thread api.Thread
	if err == nil && json.Unmarshal(raw, &thread) != nil {
		err = ErrAgentServerUnavailable
	}
	return thread, err
}

func (a *Application) resolveUpstreamDeliveries(ctx context.Context, p iam.Principal, o ProjectThreadDispatchOperation) ([]api.ThreadUpstreamDelivery, error) {
	if len(o.Dependencies) == 0 {
		return nil, nil
	}
	records, err := a.dispatchRecordsForScope(ctx, p, o.WorkspaceID, o.ProjectID, o.ParentConversationID)
	if err != nil {
		return nil, err
	}
	current := currentDispatches(records)
	out := make([]api.ThreadUpstreamDelivery, 0, len(o.Dependencies))
	for _, dep := range o.Dependencies {
		upRecord, ok := current[dep.WorkItemID]
		if !ok {
			return nil, ErrConflict
		}
		upThread, err := a.dispatchThread(ctx, p, upRecord.Operation)
		if err != nil {
			return nil, err
		}
		item := api.ThreadUpstreamDelivery{
			WorkItemID:   dep.WorkItemID,
			ThreadID:     upThread.ID,
			Title:        upThread.Title,
			InheritBase:  dep.InheritBaseline,
			Repositories: upThread.Repositories,
		}
		if upThread.Overview != nil && upThread.Overview.LatestDelivery != nil {
			d := upThread.Overview.LatestDelivery
			item.DeliveryID = d.ID
			item.DeliveryDigest = d.Digest
			item.Summary = d.Summary
			if len(d.Repositories) > 0 {
				item.Repositories = d.Repositories
			}
		}
		out = append(out, item)
	}
	return out, nil
}
func (a *Application) prepareDispatchSubmission(ctx context.Context, p iam.Principal, r *dispatchRecord, source Turn, scope projectThreadScope) error {
	o := &r.Operation
	q := o.ProjectThreadDispatchRequest
	thread, err := a.ownedProjectThread(ctx, p, source, scope, o.ThreadID)
	if err != nil {
		return err
	}
	binding := api.ThreadOperationBinding{WorkItemID: q.WorkItemID, OperationRevision: q.OperationRevision, Objective: q.Objective, AcceptanceCriteria: q.AcceptanceCriteria, ExpectedRevision: thread.Revision}
	raw, err := a.ProjectOperation(ctx, p, api.Request{Operation: "project.thread.operation", WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ConversationID: o.ThreadID, Value: dispatchPayload(binding)})
	if err != nil {
		return err
	}
	if json.Unmarshal(raw, &thread) != nil {
		return ErrAgentServerUnavailable
	}
	o.ExecutionGeneration = thread.ExecutionGeneration
	r.RequirementsRevision = thread.RequirementsRevision
	child, err := a.turns.GetConversation(ctx, p.SubjectID, q.WorkspaceID, o.ThreadID)
	if err != nil {
		return err
	}
	text := projectDispatchText(q)
	submission, err := projectThreadSubmission(source, child.Conversation, thread, "dispatch-submit-"+o.ID, text)
	if err != nil {
		return err
	}
	if len(child.Turns) > 0 {
		submission.ModelRef = nil
	}
	r.Submission = &submission
	o.Phase = "submitting"
	return nil
}
func (a *Application) submitProjectDispatch(ctx context.Context, p iam.Principal, r *dispatchRecord) error {
	o := &r.Operation
	if r.Submission == nil {
		return ErrInvalid
	}
	accepted, err := a.FindTurnAcceptance(ctx, p, o.WorkspaceID, r.Submission.IdempotencyKey)
	if err == nil {
		if accepted.Conversation.ID != o.ThreadID {
			return ErrIdempotencyConflict
		}
		o.TurnID = accepted.Turn.ID
		r.AcceptedAt = accepted.Turn.CreatedAt
		o.Phase = "accepted"
		o.FailureCode = ""
		o.FailureMessage = ""
		return nil
	}
	if !errors.Is(err, ErrNotFound) {
		o.Phase = "admission_unknown"
		return err
	}
	// querying 明确不存在之后才重发；同稳定 SubmitKey 由 Runner 持久幂等保护并发及迟到调用。
	ctx = context.WithValue(ctx, dispatchTurnBindingKey{}, dispatchTurnBinding{o.WorkItemID, o.OperationRevision, o.ExecutionGeneration, r.RequirementsRevision})
	r.Submission.ThreadSourceTurnID = r.SourceTurn
	ctx = withThreadSourceMessage(ctx, r.SourceMessageID)
	accepted, err = a.SubmitTurn(ctx, p, *r.Submission)
	if err != nil {
		if dispatchBlockedError(err) {
			r.ResumePhase = "submitting"
			o.Phase = "blocked"
		} else {
			o.Phase = "admission_unknown"
		}
		return err
	}
	o.TurnID = accepted.Turn.ID
	r.AcceptedAt = accepted.Turn.CreatedAt
	o.Phase = "accepted"
	o.FailureCode = ""
	o.FailureMessage = ""
	return nil
}
func (a *Application) settleProjectDispatch(ctx context.Context, p iam.Principal, r *dispatchRecord) error {
	detail, err := a.turns.GetConversation(ctx, p.SubjectID, r.Operation.WorkspaceID, r.Operation.ThreadID)
	if err != nil {
		return err
	}
	turn, ok := effectiveDispatchTurn(detail.Turns, r.Operation.TurnID, r.Operation.ExecutionGeneration, r.SourceTurn)
	if !ok {
		return ErrNotFound
	}
	if turn.Status == TurnCanceled {
		return a.confirmDispatchTurnStopped(ctx, p, r, turn.ID)
	}
	if turn.Status == TurnSucceeded || turn.Status == TurnFailed {
		r.Operation.Phase = "settled"
	}
	return nil
}
func (a *Application) cancelProjectDispatchExecution(ctx context.Context, p iam.Principal, r *dispatchRecord) error {
	o := &r.Operation
	if r.Submission == nil {
		o.Phase = "cancelled"
		return nil
	}
	raw, err := a.ProjectOperation(ctx, p, api.Request{Operation: "project.thread.admission.close", WorkspaceID: o.WorkspaceID, ProjectID: o.ProjectID, ConversationID: o.ThreadID, IdempotencyKey: r.Submission.IdempotencyKey, Value: dispatchPayload(map[string]any{"workItemId": o.WorkItemID, "operationRevision": o.OperationRevision})})
	if err != nil {
		return err
	}
	var closed struct {
		Closed     bool            `json:"closed"`
		Acceptance *api.Acceptance `json:"acceptance"`
	}
	if json.Unmarshal(raw, &closed) != nil || !closed.Closed {
		return ErrAgentServerUnavailable
	}
	if closed.Acceptance == nil {
		o.Phase = "cancelled"
		return nil
	}
	accepted, err := a.FindTurnAcceptance(ctx, p, o.WorkspaceID, r.Submission.IdempotencyKey)
	if err != nil {
		return err
	}
	o.TurnID = accepted.Turn.ID
	r.AcceptedAt = accepted.Turn.CreatedAt
	return a.cancelAcceptedDispatch(ctx, p, r)
}
func (a *Application) cancelAcceptedDispatch(ctx context.Context, p iam.Principal, r *dispatchRecord) error {
	o := &r.Operation
	detail, err := a.turns.GetConversation(ctx, p.SubjectID, o.WorkspaceID, o.ThreadID)
	if err != nil {
		return err
	}
	turn, ok := effectiveDispatchTurn(detail.Turns, o.TurnID, o.ExecutionGeneration, r.SourceTurn)
	if !ok {
		return ErrNotFound
	}
	if turn.Status == TurnSucceeded || turn.Status == TurnFailed {
		o.Phase = "settled"
		return nil
	}
	if turn.Status == TurnCanceled || turn.Status == TurnYielded {
		return a.confirmDispatchTurnStopped(ctx, p, r, turn.ID)
	}
	_, _, err = a.CancelTurn(ctx, p, CancelTurnRequest{WorkspaceID: o.WorkspaceID, ConversationID: o.ThreadID, TurnID: turn.ID, ExpectedRevision: turn.Revision})
	o.Phase = "cancel_requested"
	return err
}

type dispatchTurnBindingKey struct{}
type dispatchTurnBinding struct {
	workItemID           string
	revision             uint64
	executionGeneration  uint64
	requirementsRevision uint64
}

func (a *Application) confirmDispatchTurnStopped(ctx context.Context, p iam.Principal, r *dispatchRecord, turnID string) error {
	waiter, ok := a.turns.repository.(interface {
		WaitThreadTurnStopped(context.Context, string, string, string, string) (api.TurnStopped, error)
	})
	if !ok {
		return ErrCapabilityUnavailable
	}
	stopped, err := waiter.WaitThreadTurnStopped(ctx, p.SubjectID, r.Operation.WorkspaceID, r.Operation.ThreadID, turnID)
	if err != nil {
		return err
	}
	if !stopped.Stopped {
		return ErrConflict
	}
	r.Operation.Phase = "cancelled"
	return nil
}

func validDispatchPrincipal(p iam.Principal, o ProjectThreadDispatchOperation) bool {
	return p.SubjectID == o.UserID && !p.IsService() && p.CanAccessWorkspace(o.WorkspaceID) && dispatchOrganization(p, o.WorkspaceID) == o.OrganizationID
}
func dispatchBlockedError(err error) bool {
	return errors.Is(err, ErrForbidden) || errors.Is(err, ErrIdempotencyConflict) || errors.Is(err, ErrInvalid)
}

func (a *Application) runClaimedDispatch(ctx context.Context, r *dispatchRecord) error {
	p, err := a.dispatchPrincipals.ResolveActivePrincipal(ctx, r.Operation.UserID)
	if err != nil {
		return err
	}
	if !validDispatchPrincipal(p, r.Operation) {
		return ErrForbidden
	}
	if r.Operation.Phase == "blocked" && r.ResumePhase != "" {
		r.Operation.Phase = r.ResumePhase
	}
	return a.advanceProjectDispatch(ctx, p, r)
}
func dispatchRetry(r *dispatchRecord, err error) {
	if err != nil {
		r.Operation.FailureCode = "dispatch_retry"
		r.Operation.FailureMessage = err.Error()
		if dispatchBlockedError(err) {
			if r.Operation.Phase != "blocked" {
				r.ResumePhase = r.Operation.Phase
			}
			r.Operation.Phase = "blocked"
			r.Operation.FailureCode = "dispatch_forbidden_or_conflict"
		}
	}
	r.AvailableAt = time.Now().UTC().Add(2 * time.Second)
	if r.Operation.Phase == "blocked" {
		r.AvailableAt = time.Now().UTC().Add(30 * time.Second)
	}
}

func dispatchAdmissionPending(phase string) bool {
	return phase == "submitting" || phase == "admission_unknown"
}
func (a *Application) recoverDispatchAcceptance(ctx context.Context, p iam.Principal, r *dispatchRecord) (bool, error) {
	if r.Submission == nil {
		return false, ErrInvalid
	}
	accepted, err := a.FindTurnAcceptance(ctx, p, r.Operation.WorkspaceID, r.Submission.IdempotencyKey)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		r.Operation.Phase = "admission_unknown"
		return false, err
	}
	if accepted.Conversation.ID != r.Operation.ThreadID {
		return false, ErrIdempotencyConflict
	}
	r.Operation.TurnID = accepted.Turn.ID
	r.AcceptedAt = accepted.Turn.CreatedAt
	r.Operation.Phase = "accepted"
	r.Operation.FailureCode = ""
	r.Operation.FailureMessage = ""
	return true, nil
}
