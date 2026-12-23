package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (a *Application) dispatchRecordsForScope(ctx context.Context, p iam.Principal, workspace, project, parent string) ([]dispatchRecord, error) {
	authority, err := a.RunnerDispatchAuthority(ctx, p, workspace, project, parent)
	if err != nil {
		return nil, err
	}
	if authority == nil {
		return a.dispatches.ListDispatches(ctx, p.SubjectID, workspace, project, parent)
	}
	raw, err := a.CallRunnerProjectDispatch(ctx, p, api.DispatchList, api.ProjectDispatchCommand{Authority: *authority})
	if err != nil {
		return nil, err
	}
	var values []api.ProjectDispatchRecord
	if json.Unmarshal(raw, &values) != nil {
		return nil, ErrAgentServerUnavailable
	}
	result := make([]dispatchRecord, 0, len(values))
	for _, value := range values {
		if value.Authority != *authority {
			return nil, ErrForbidden
		}
		record, err := legacyRecordFromRunner(value)
		if err != nil {
			return nil, err
		}
		result = append(result, record)
	}
	return result, nil
}

func (a *Application) createRunnerDispatch(ctx context.Context, p iam.Principal, authority native.ProjectDispatchAuthority, q ProjectThreadDispatchRequest) (ProjectThreadDispatchOperation, error) {
	old, err := a.getRunnerDispatch(ctx, p, authority, q.WorkItemID, q.OperationRevision)
	if err == nil {
		if old.InputSHA256 != dispatchDigest(q) {
			return ProjectThreadDispatchOperation{}, ErrIdempotencyConflict
		}
		return runnerPublicOperation(old.Operation)
	}
	if !isDispatchNotFound(err) {
		return ProjectThreadDispatchOperation{}, err
	}
	record, err := a.PrepareRunnerDispatchRegistration(ctx, p, authority, q.SourceTurnID, dispatchPayload(q))
	if err != nil {
		return ProjectThreadDispatchOperation{}, err
	}
	if record.Operation.Phase == "planned" {
		return runnerPublicOperation(record.Operation)
	}
	raw, err := a.CallRunnerProjectDispatch(ctx, p, api.DispatchCreate, api.ProjectDispatchCommand{Authority: authority, Record: &record})
	if err != nil {
		return ProjectThreadDispatchOperation{}, err
	}
	result, err := decodeRunnerDispatchRecord(raw, authority, q.WorkItemID, q.OperationRevision)
	if err != nil {
		return ProjectThreadDispatchOperation{}, err
	}
	return runnerPublicOperation(result.Operation)
}

func runnerPublicOperation(value api.ProjectDispatchOperation) (ProjectThreadDispatchOperation, error) {
	var result ProjectThreadDispatchOperation
	err := convertLocal(value, &result)
	return result, err
}

func (a *Application) getRunnerDispatch(ctx context.Context, p iam.Principal, authority native.ProjectDispatchAuthority, work string, revision uint64) (api.ProjectDispatchRecord, error) {
	raw, err := a.CallRunnerProjectDispatch(ctx, p, api.DispatchGet, api.ProjectDispatchCommand{Authority: authority, WorkItemID: work, OperationRevision: revision})
	if err != nil {
		return api.ProjectDispatchRecord{}, err
	}
	return decodeRunnerDispatchRecord(raw, authority, work, revision)
}

func decodeRunnerDispatchRecord(raw json.RawMessage, authority native.ProjectDispatchAuthority, work string, revision uint64) (api.ProjectDispatchRecord, error) {
	var result api.ProjectDispatchRecord
	if json.Unmarshal(raw, &result) != nil {
		return result, ErrAgentServerUnavailable
	}
	if result.Authority != authority || result.Operation.WorkItemID != work || result.Operation.OperationRevision != revision {
		return result, ErrForbidden
	}
	return result, nil
}

func (a *Application) decideRunnerDispatch(ctx context.Context, p iam.Principal, authority native.ProjectDispatchAuthority, q ProjectThreadDispatchDecision, cancel bool) (ProjectThreadDispatchOperation, error) {
	var decision api.ProjectDispatchDecision
	if err := convertLocal(q, &decision); err != nil {
		return ProjectThreadDispatchOperation{}, err
	}
	if cancel {
		decision.Decision = "cancel"
	}
	if decision.Decision != "approve" && decision.Decision != "reject" && decision.Decision != "cancel" {
		return ProjectThreadDispatchOperation{}, ErrInvalid
	}
	repo := a.dispatches.(runnerDispatchRegistry)
	replay, err := repo.RunnerDispatchDecisionReplay(ctx, authority, decision)
	if err != nil {
		return ProjectThreadDispatchOperation{}, err
	}
	record, err := a.getRunnerDispatch(ctx, p, authority, q.WorkItemID, q.OperationRevision)
	if err != nil {
		return ProjectThreadDispatchOperation{}, err
	}
	if err = validateRunnerDispatchDecision(record, decision, replay, cancel); err != nil {
		return runnerPublicWithError(record.Operation, err)
	}
	if err = repo.RecordRunnerDispatchDecision(ctx, authority, decision); err != nil {
		return runnerPublicWithError(record.Operation, err)
	}
	return a.ApplyRunnerDispatchDecision(ctx, p, authority, decision, cancel)
}

func validateRunnerDispatchDecision(record api.ProjectDispatchRecord, q api.ProjectDispatchDecision, replay, cancel bool) error {
	if replay {
		return nil
	}
	if q.ExpectedRevision != record.Operation.Revision || q.RequestSHA256 != record.Operation.RequestSHA256 {
		return ErrConflict
	}
	if !cancel && record.Operation.Phase != "awaiting_approval" {
		return ErrConflict
	}
	return nil
}

func (a *Application) ApplyRunnerDispatchDecision(ctx context.Context, p iam.Principal, authority native.ProjectDispatchAuthority, decision api.ProjectDispatchDecision, cancel bool) (ProjectThreadDispatchOperation, error) {
	operation := api.DispatchDecide
	if cancel {
		operation = api.DispatchCancel
	}
	raw, err := a.CallRunnerProjectDispatch(ctx, p, operation, api.ProjectDispatchCommand{Authority: authority, Decision: &decision})
	if err != nil {
		return ProjectThreadDispatchOperation{}, err
	}
	result, err := decodeRunnerDispatchRecord(raw, authority, decision.WorkItemID, decision.OperationRevision)
	if err != nil {
		return ProjectThreadDispatchOperation{}, err
	}
	repo := a.dispatches.(runnerDispatchRegistry)
	if err = repo.ApplyRunnerDispatchDecision(ctx, authority, decision); err != nil {
		return ProjectThreadDispatchOperation{}, err
	}
	return runnerPublicOperation(result.Operation)
}

func runnerPublicWithError(value api.ProjectDispatchOperation, err error) (ProjectThreadDispatchOperation, error) {
	result, convertErr := runnerPublicOperation(value)
	if convertErr != nil {
		return result, convertErr
	}
	return result, err
}

func isDispatchNotFound(err error) bool { return errors.Is(err, ErrNotFound) }

func (a *Application) dispatchRecordForScope(ctx context.Context, p iam.Principal, q ProjectThreadDispatchRequest) (dispatchRecord, error) {
	authority, err := a.RunnerDispatchAuthority(ctx, p, q.WorkspaceID, q.ProjectID, q.ParentConversationID)
	if err != nil {
		return dispatchRecord{}, err
	}
	if authority == nil {
		return a.dispatches.GetDispatch(ctx, dispatchID(p, q))
	}
	value, err := a.getRunnerDispatch(ctx, p, *authority, q.WorkItemID, q.OperationRevision)
	if err != nil {
		return dispatchRecord{}, err
	}
	return legacyRecordFromRunner(value)
}
