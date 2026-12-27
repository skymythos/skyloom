package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"

	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type runnerDispatchClaimKey struct{}

// PrepareRunnerDispatchClaim 将本地持久意图推进到平台授权边界，不负责本地队列或依赖调度。
func (a *Application) PrepareRunnerDispatchClaim(ctx context.Context, p iam.Principal, preparation api.ProjectDispatchPreparation) (string, error) {
	record := preparation.Record
	ctx = environment.WithMachine(ctx, record.Authority.MachineID)
	var target environment.RuntimeConstraint
	if len(record.Target) > 0 && json.Unmarshal(record.Target, &target) != nil {
		return "", ErrInvalid
	}
	if target.OwnerID != "" {
		ctx = environment.WithRuntimeConstraint(ctx, target)
	}
	request, source, scope, err := a.validateRunnerDispatchPreparation(ctx, p, preparation)
	if err != nil {
		return "", err
	}
	approved, err := a.runnerDispatchApproval(ctx, p, record, source)
	if err != nil {
		return "", err
	}
	if !approved {
		return "awaiting_approval", nil
	}
	switch preparation.Kind {
	case "thread":
		return "allow", a.prepareRunnerDispatchThread(ctx, p, record, source, scope)
	case "admission":
		return "accepted", a.submitRunnerDispatch(ctx, p, preparation, request, source, scope)
	default:
		return "", ErrInvalid
	}
}

func (a *Application) validateRunnerDispatchPreparation(ctx context.Context, p iam.Principal, preparation api.ProjectDispatchPreparation) (ProjectThreadDispatchRequest, Turn, projectThreadScope, error) {
	r := preparation.Record
	o := r.Operation
	var request ProjectThreadDispatchRequest
	if convertLocal(o.ProjectDispatchRequest, &request) != nil {
		return request, Turn{}, projectThreadScope{}, ErrInvalid
	}
	request.SourceTurnID = r.SourceTurn
	request, err := normalizeDispatch(request)
	if err != nil {
		return request, Turn{}, projectThreadScope{}, err
	}
	if !validRunnerDispatchClaim(p, preparation, request) {
		return request, Turn{}, projectThreadScope{}, ErrForbidden
	}
	registered, err := a.RunnerDispatchRegistrationValid(ctx, p, r)
	if err != nil {
		return request, Turn{}, projectThreadScope{}, err
	}
	if !registered {
		return request, Turn{}, projectThreadScope{}, ErrForbidden
	}
	source, scope, err := a.dispatchParent(ctx, p, request)
	if err != nil {
		return request, source, scope, err
	}
	if !validRunnerDispatchParent(r, source, scope) {
		return request, source, scope, ErrConflict
	}
	source, err = a.frozenRunnerDispatchSource(ctx, p, r, source)
	if err != nil {
		return request, source, scope, err
	}
	return request, source, scope, nil
}

func validRunnerDispatchParent(record api.ProjectDispatchRecord, source Turn, scope projectThreadScope) bool {
	return !scope.project.Archived && scope.conversation.EnvironmentGeneration == record.EnvironmentGeneration && source.ID == record.SourceTurn
}

func validRunnerDispatchClaim(p iam.Principal, preparation api.ProjectDispatchPreparation, request ProjectThreadDispatchRequest) bool {
	r, claim, o := preparation.Record, preparation.Claim, preparation.Record.Operation
	authority := r.Authority
	if !validRunnerDispatchScope(p, authority, o, request) {
		return false
	}
	if authority.Epoch == 0 || claim.AuthorityEpoch != authority.Epoch || claim.OperationID != o.ID || claim.Fence == 0 || claim.Fence != r.Fence {
		return false
	}
	return r.SourceTurn != "" && r.SubmitKey == "dispatch-submit-"+o.ID && o.ID == dispatchID(p, request) && validRunnerDispatchDigests(r)
}

func validRunnerDispatchScope(p iam.Principal, authority api.ProjectDispatchAuthority, operation api.ProjectDispatchOperation, request ProjectThreadDispatchRequest) bool {
	return validDispatchPrincipal(p, ProjectThreadDispatchOperation{ProjectThreadDispatchRequest: request, UserID: operation.UserID, OrganizationID: operation.OrganizationID}) &&
		authority.UserID == p.SubjectID && authority.OrganizationID == operation.OrganizationID && authority.WorkspaceID == request.WorkspaceID &&
		authority.ProjectID == request.ProjectID && authority.ParentConversationID == request.ParentConversationID
}

func validRunnerDispatchDigests(record api.ProjectDispatchRecord) bool {
	var input, frozen ProjectThreadDispatchRequest
	if convertLocal(record.Input, &input) != nil || convertLocal(record.Operation.ProjectDispatchRequest, &frozen) != nil {
		return false
	}
	if !sameRunnerDispatchIdentity(input, frozen) || record.InputSHA256 != dispatchDigest(input) {
		return false
	}
	if !matchesRunnerDispatchInput(input, frozen) {
		return false
	}
	var target environment.RuntimeConstraint
	if len(record.Target) > 0 && json.Unmarshal(record.Target, &target) != nil {
		return false
	}
	digest := dispatchHash([]any{dispatchDigest(frozen), target, record.Authority.MachineID, record.EnvironmentGeneration})
	return digest == record.Operation.RequestSHA256
}

func sameRunnerDispatchIdentity(input, frozen ProjectThreadDispatchRequest) bool {
	return input.WorkspaceID == frozen.WorkspaceID && input.ProjectID == frozen.ProjectID && input.ParentConversationID == frozen.ParentConversationID && input.WorkItemID == frozen.WorkItemID && input.OperationRevision == frozen.OperationRevision
}

func matchesRunnerDispatchInput(input, frozen ProjectThreadDispatchRequest) bool {
	if input.RuntimeID != "" && input.RuntimeID != frozen.RuntimeID {
		return false
	}
	if input.ModelRef != nil && dispatchHash(input.ModelRef) != dispatchHash(frozen.ModelRef) {
		return false
	}
	if input.Repositories != nil && dispatchHash(input.Repositories) != dispatchHash(frozen.Repositories) {
		return false
	}
	if input.ExistingThreadID != "" && input.ExistingThreadID != frozen.ExistingThreadID {
		return false
	}
	frozen.RuntimeID, frozen.ModelRef, frozen.Repositories, frozen.ExistingThreadID = input.RuntimeID, input.ModelRef, input.Repositories, input.ExistingThreadID
	return dispatchDigest(input) == dispatchDigest(frozen)
}

func (a *Application) runnerDispatchApproval(ctx context.Context, p iam.Principal, record api.ProjectDispatchRecord, source Turn) (bool, error) {
	var operation ProjectThreadDispatchOperation
	if err := convertLocal(record.Operation, &operation); err != nil {
		return false, err
	}
	// 批准不得从 Runner 的可变记录取值；仅平台 receipt 能恢复批准身份。
	operation.ApprovedRevision, operation.ApprovedSHA256 = 0, ""
	local := dispatchRecord{Operation: operation}
	if err := a.authorizeDispatchAdvance(ctx, p, &local, source); err != nil {
		return false, err
	}
	if local.Operation.Phase != "awaiting_approval" {
		return true, nil
	}
	return a.RunnerDispatchApproved(ctx, p, record)
}

func (a *Application) prepareRunnerDispatchThread(ctx context.Context, p iam.Principal, record api.ProjectDispatchRecord, source Turn, scope projectThreadScope) error {
	o := record.Operation
	thread, err := a.loadProjectThread(ctx, p, o.WorkspaceID, o.ProjectID, o.ThreadID)
	if o.ExistingThreadID != "" || (err == nil && thread.State != api.ThreadFailed) {
		return validateExistingRunnerDispatchThread(thread, err, o, source)
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if err = validateDispatchRepositoryScope(scope.project, o.Repositories); err != nil {
		return err
	}
	repository, ok := a.turns.repository.(projectRepository)
	if !ok {
		return ErrCapabilityUnavailable
	}
	value := api.ThreadCreate{SourceMessageID: record.SourceMessageID, ParentConversationID: o.ParentConversationID, Title: o.Title, Objective: o.Objective, Repositories: o.Repositories, RuntimeID: o.RuntimeID, ModelRef: o.ModelRef}
	_, err = a.prepareThreadCreation(ctx, p, repository, api.Request{Operation: "project.thread.create", WorkspaceID: o.WorkspaceID, ProjectID: o.ProjectID, ConversationID: o.ThreadID, IdempotencyKey: "dispatch-create-" + dispatchWorkKeyFromRunner(record), Value: dispatchPayload(value)})
	return err
}

func validateExistingRunnerDispatchThread(thread api.Thread, err error, o api.ProjectDispatchOperation, source Turn) error {
	if err != nil {
		return err
	}
	if thread.ParentConversationID != source.ConversationID {
		return ErrForbidden
	}
	if thread.Archived || thread.ID != o.ThreadID || (o.ExistingThreadID != "" && thread.ID != o.ExistingThreadID) {
		return ErrConflict
	}
	if thread.State == api.ThreadPreparing {
		return errors.New("project thread is still preparing")
	}
	if thread.State != api.ThreadActive {
		return ErrConflict
	}
	return nil
}

func dispatchWorkKeyFromRunner(record api.ProjectDispatchRecord) string {
	var operation ProjectThreadDispatchOperation
	_ = convertLocal(record.Operation, &operation)
	return dispatchWorkKey(operation)
}

func (a *Application) submitRunnerDispatch(ctx context.Context, p iam.Principal, preparation api.ProjectDispatchPreparation, request ProjectThreadDispatchRequest, source Turn, scope projectThreadScope) error {
	r := preparation.Record
	thread, err := a.ownedProjectThread(ctx, p, source, scope, r.Operation.ThreadID)
	if err != nil {
		return err
	}
	if thread.WorkItemID != request.WorkItemID || thread.OperationRevision != request.OperationRevision || thread.ExecutionGeneration != r.Operation.ExecutionGeneration {
		return ErrConflict
	}
	child, err := a.turns.GetConversation(ctx, p.SubjectID, request.WorkspaceID, thread.ID)
	if err != nil {
		return err
	}
	submission, err := projectThreadSubmission(source, child.Conversation, thread, r.SubmitKey, projectDispatchText(request))
	if err != nil {
		return err
	}
	if len(child.Turns) > 0 {
		submission.ModelRef = nil
	}
	ctx = context.WithValue(ctx, dispatchTurnBindingKey{}, dispatchTurnBinding{request.WorkItemID, request.OperationRevision, thread.ExecutionGeneration, thread.RequirementsRevision})
	ctx = context.WithValue(ctx, runnerDispatchClaimKey{}, preparation.Claim)
	ctx = withThreadSourceMessage(ctx, r.SourceMessageID)
	_, err = a.SubmitTurn(ctx, p, submission)
	return err
}

func runnerDispatchDisposition(err error) string {
	if errors.Is(err, ErrForbidden) || errors.Is(err, ErrInvalid) || errors.Is(err, ErrConflict) || errors.Is(err, ErrIdempotencyConflict) {
		return "blocked"
	}
	return "retry"
}
