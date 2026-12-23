package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/projectdispatch"
)

type runnerDispatchRegistrationRepository interface {
	RunnerDispatchRegistration(context.Context, native.ProjectDispatchAuthority, string) (api.ProjectDispatchRecord, error)
	SaveRunnerDispatchRegistration(context.Context, api.ProjectDispatchRecord) (api.ProjectDispatchRecord, error)
}

// PrepareRunnerDispatchRegistration 冻结平台授权输入；派发阶段、依赖图和队列只在 Runner 提交。
func (a *Application) PrepareRunnerDispatchRegistration(ctx context.Context, p iam.Principal, authority native.ProjectDispatchAuthority, sourceTurn string, arguments json.RawMessage) (api.ProjectDispatchRecord, error) {
	q, err := a.runnerDispatchRegistrationInput(ctx, p, authority, sourceTurn, arguments)
	if err != nil {
		return api.ProjectDispatchRecord{}, err
	}
	return a.freezeRunnerDispatchRegistration(ctx, p, authority, q)
}

func (a *Application) runnerDispatchRegistrationInput(ctx context.Context, p iam.Principal, authority native.ProjectDispatchAuthority, sourceTurn string, arguments json.RawMessage) (ProjectThreadDispatchRequest, error) {
	var q ProjectThreadDispatchRequest
	if json.Unmarshal(arguments, &q) != nil {
		return q, ErrInvalid
	}
	q.WorkspaceID, q.ProjectID, q.ParentConversationID, q.SourceTurnID = authority.WorkspaceID, authority.ProjectID, authority.ParentConversationID, sourceTurn
	q, err := normalizeDispatch(q)
	if err != nil {
		return q, err
	}
	current, err := a.RunnerDispatchAuthority(ctx, p, q.WorkspaceID, q.ProjectID, q.ParentConversationID)
	if err != nil {
		return q, err
	}
	if current == nil || *current != authority {
		return q, ErrForbidden
	}
	return q, nil
}

func (a *Application) freezeRunnerDispatchRegistration(ctx context.Context, p iam.Principal, authority native.ProjectDispatchAuthority, q ProjectThreadDispatchRequest) (api.ProjectDispatchRecord, error) {
	source, scope, err := a.dispatchParent(ctx, p, q)
	if err != nil {
		return api.ProjectDispatchRecord{}, err
	}
	repo, ok := a.dispatches.(runnerDispatchRegistrationRepository)
	if !ok {
		return api.ProjectDispatchRecord{}, ErrCapabilityUnavailable
	}
	previous, err := repo.RunnerDispatchRegistration(ctx, authority, dispatchID(p, q))
	if err == nil {
		if previous.InputSHA256 != dispatchDigest(q) {
			return previous, ErrIdempotencyConflict
		}
		return previous, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return previous, err
	}
	return a.newRunnerDispatchRegistration(ctx, p, authority, q, source, scope, repo)
}

func (a *Application) newRunnerDispatchRegistration(ctx context.Context, p iam.Principal, authority native.ProjectDispatchAuthority, q ProjectThreadDispatchRequest, source Turn, scope projectThreadScope, repo runnerDispatchRegistrationRepository) (api.ProjectDispatchRecord, error) {
	var input api.ProjectDispatchRequest
	if err := convertLocal(q, &input); err != nil {
		return api.ProjectDispatchRecord{}, err
	}
	frozen, err := a.newDispatchRecord(ctx, p, q, source, scope)
	if err != nil {
		return api.ProjectDispatchRecord{}, err
	}
	if a.DispatchRootAdmission != nil && frozen.Operation.Phase != "planned" {
		if err = a.DispatchRootAdmission(ctx, p, source, q.ProjectID); err != nil {
			return api.ProjectDispatchRecord{}, err
		}
	}
	record, err := runnerRecordFromLegacy(frozen, authority)
	if err != nil {
		return record, err
	}
	record.Input = input
	if frozen.Operation.Phase == "planned" {
		return record, nil
	}
	return repo.SaveRunnerDispatchRegistration(ctx, record)
}

func runnerRecordFromLegacy(record dispatchRecord, authority native.ProjectDispatchAuthority) (api.ProjectDispatchRecord, error) {
	var operation api.ProjectDispatchOperation
	if err := convertLocal(record.Operation, &operation); err != nil {
		return api.ProjectDispatchRecord{}, err
	}
	return api.ProjectDispatchRecord{Authority: authority, Operation: operation, InputSHA256: record.InputSHA256, EnvironmentGeneration: record.EnvironmentGeneration, SourceTurn: record.SourceTurn, SourceMessageID: record.SourceMessageID, SubmitKey: "dispatch-submit-" + operation.ID, AvailableAt: record.AvailableAt, Target: dispatchPayload(record.Target)}, nil
}

func legacyRecordFromRunner(value api.ProjectDispatchRecord) (dispatchRecord, error) {
	var record dispatchRecord
	if err := convertLocal(value.Operation, &record.Operation); err != nil {
		return record, err
	}
	if len(value.Target) > 0 && json.Unmarshal(value.Target, &record.Target) != nil {
		return record, ErrInvalid
	}
	record.InputSHA256, record.SourceTurn, record.SourceMessageID = value.InputSHA256, value.SourceTurn, value.SourceMessageID
	record.EnvironmentGeneration, record.MachineID = value.EnvironmentGeneration, value.Authority.MachineID
	record.AcceptedAt, record.AvailableAt = value.AcceptedAt, value.AvailableAt
	return record, nil
}

func registrationFingerprint(record api.ProjectDispatchRecord) string {
	var target environment.RuntimeConstraint
	if len(record.Target) > 0 && json.Unmarshal(record.Target, &target) != nil {
		return ""
	}
	return projectdispatch.Hash([]any{record.Authority, record.InputSHA256, record.Operation.RequestSHA256, record.SourceTurn, record.SourceMessageID, record.EnvironmentGeneration, target, record.SubmitKey})
}

// RunnerDispatchRegistrationValid 核对不可变平台授权快照，不能靠 Runner 自报 hash 证明授权来源。
func (a *Application) RunnerDispatchRegistrationValid(ctx context.Context, p iam.Principal, record api.ProjectDispatchRecord) (bool, error) {
	authority, err := a.RunnerDispatchAuthority(ctx, p, record.Operation.WorkspaceID, record.Operation.ProjectID, record.Operation.ParentConversationID)
	if err != nil {
		return false, err
	}
	if authority == nil || *authority != record.Authority {
		return false, ErrForbidden
	}
	repo, ok := a.dispatches.(runnerDispatchRegistrationRepository)
	if !ok {
		return false, ErrCapabilityUnavailable
	}
	stored, err := repo.RunnerDispatchRegistration(ctx, *authority, record.Operation.ID)
	if err != nil {
		return false, err
	}
	expected := registrationFingerprint(stored)
	return expected != "" && expected == registrationFingerprint(record), nil
}
