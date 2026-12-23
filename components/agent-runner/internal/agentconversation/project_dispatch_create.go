package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/projectdispatch"
)

func dispatchDomainError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, projectdispatch.ErrInvalid):
		return ErrInvalid
	case errors.Is(err, projectdispatch.ErrForbidden):
		return ErrForbidden
	default:
		return ErrConflict
	}
}

func (s *Store) createDispatch(ctx context.Context, command api.ProjectDispatchCommand) (any, error) {
	input, err := s.validateNewDispatch(command)
	if err != nil {
		return nil, err
	}
	a, o := command.Authority, input.Operation
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err = dispatchAuthority(ctx, tx, a); err != nil {
		return nil, err
	}
	prior, err := replayDispatchCreate(ctx, tx, input)
	if err != nil {
		return nil, err
	}
	if prior != nil {
		return *prior, tx.Commit()
	}
	phase, err := s.dispatchInitialPhase(ctx, tx, input)
	if err != nil {
		return nil, err
	}
	input.Operation.Phase = phase
	if phase == "planned" {
		return input, tx.Commit()
	}
	if err = s.validateDispatchGraph(ctx, tx, input); err != nil {
		return nil, err
	}
	input = initialDispatchRecord(input)
	_, err = tx.ExecContext(ctx, `INSERT INTO project_dispatch_records(id,workspace,project,parent,work,operation_revision,document) VALUES(?,?,?,?,?,?,?)`, o.ID, a.WorkspaceID, a.ProjectID, a.ParentConversationID, o.WorkItemID, o.OperationRevision, encode(input))
	if err != nil {
		return nil, err
	}
	return input, tx.Commit()
}

func replayDispatchCreate(ctx context.Context, tx *sql.Tx, input api.ProjectDispatchRecord) (*api.ProjectDispatchRecord, error) {
	o := input.Operation
	prior, err := dispatchRecord(ctx, tx, input.Authority, o.WorkItemID, o.OperationRevision)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if prior.Operation.ID != o.ID || prior.InputSHA256 != input.InputSHA256 {
		return nil, ErrConflict
	}
	return &prior, nil
}

func (s *Store) validateNewDispatch(command api.ProjectDispatchCommand) (api.ProjectDispatchRecord, error) {
	if command.Record == nil {
		return api.ProjectDispatchRecord{}, ErrInvalid
	}
	input := *command.Record
	a, o := command.Authority, input.Operation
	if !validNewDispatchScope(input, a, s.owner) || !validNewDispatchIdentity(input) {
		return input, ErrInvalid
	}
	input, err := normalizeDispatchTarget(input, a)
	if err != nil {
		return input, err
	}
	if !validFrozenDispatchInput(input) {
		return input, ErrInvalid
	}
	if _, err := projectdispatch.Normalize(o.ProjectDispatchRequest); err != nil {
		return input, dispatchDomainError(err)
	}
	if o.Phase != "pending_capacity" && o.Phase != "awaiting_approval" && o.Phase != "planned" {
		return input, ErrInvalid
	}
	return input, nil
}

func normalizeDispatchTarget(input api.ProjectDispatchRecord, a api.ProjectDispatchAuthority) (api.ProjectDispatchRecord, error) {
	if len(input.Target) == 0 || string(input.Target) == "null" {
		return input, nil
	}
	target, err := sanitizeDispatchTarget(input.Target, a)
	if err != nil {
		return input, err
	}
	input.Target = target
	return input, nil
}

func validNewDispatchScope(input api.ProjectDispatchRecord, a api.ProjectDispatchAuthority, owner string) bool {
	o := input.Operation
	return input.Authority == a && o.UserID == a.UserID && o.OrganizationID == a.OrganizationID && o.WorkspaceID == a.WorkspaceID && o.ProjectID == a.ProjectID && o.ParentConversationID == a.ParentConversationID && a.UserID == owner
}
func validNewDispatchIdentity(input api.ProjectDispatchRecord) bool {
	o := input.Operation
	return input.EnvironmentGeneration != 0 && validID(input.SourceTurn) && validID(o.ID) && validID(o.ThreadID) && len(input.InputSHA256) == 64 && len(o.RequestSHA256) == 64 && input.SubmitKey == "dispatch-submit-"+o.ID
}

func (s *Store) dispatchInitialPhase(ctx context.Context, tx *sql.Tx, input api.ProjectDispatchRecord) (string, error) {
	source, err := s.dispatchInitialSource(ctx, tx, input)
	if err != nil {
		return "", err
	}
	parent, err := s.dispatchInitialParent(ctx, tx, input)
	if err != nil {
		return "", err
	}
	if source.WorkMode == "plan" {
		return "planned", nil
	}
	if parent.ActionMode == "confirm_each" {
		return "awaiting_approval", nil
	}
	return input.Operation.Phase, nil
}

func (s *Store) dispatchInitialSource(ctx context.Context, tx *sql.Tx, input api.ProjectDispatchRecord) (api.Turn, error) {
	a := input.Authority
	source, err := s.turn(ctx, tx, a.WorkspaceID, a.ParentConversationID, input.SourceTurn)
	if err != nil {
		return source, err
	}
	if requireDispatchRunningSource(ctx) && source.Status != "running" {
		return source, ErrForbidden
	}
	if source.UserID != s.owner || sharedSessionTurn(source) {
		return source, ErrForbidden
	}
	if input.SourceMessageID != "" {
		_, err = s.verifiedSourceMessage(ctx, tx, a.WorkspaceID, a.ParentConversationID, input.SourceTurn, input.SourceMessageID)
	}
	return source, err
}

func (s *Store) dispatchInitialParent(ctx context.Context, tx *sql.Tx, input api.ProjectDispatchRecord) (api.Conversation, error) {
	a := input.Authority
	parent, err := s.conversation(ctx, tx, a.WorkspaceID, a.ParentConversationID)
	if err != nil {
		return parent, err
	}
	project, err := s.project(ctx, tx, a.WorkspaceID, a.ProjectID, true)
	if err != nil {
		return parent, err
	}
	if parent.UserID != s.owner || parent.ProjectID != a.ProjectID || parent.EnvironmentGeneration != input.EnvironmentGeneration || !projectMainSession(localProjectScope{parent, project}) || project.Archived {
		return parent, ErrForbidden
	}
	return parent, nil
}

func (s *Store) validateDispatchGraph(ctx context.Context, tx *sql.Tx, input api.ProjectDispatchRecord) error {
	a, o := input.Authority, input.Operation
	records, err := dispatchRecords(ctx, tx, a)
	if err != nil {
		return err
	}
	current := projectdispatch.Current(records)
	if previous, ok := current[o.WorkItemID]; ok {
		if err = dispatchDomainError(projectdispatch.ValidNext(previous.Operation, o)); err != nil {
			return err
		}
	} else if o.ExpectedRevision != 0 {
		return ErrConflict
	}
	if err = dispatchDomainError(projectdispatch.ValidateDependencies(o, current)); err != nil {
		return err
	}
	return s.validateDispatchThread(ctx, tx, a, o)
}

func (s *Store) validateDispatchThread(ctx context.Context, tx *sql.Tx, a api.ProjectDispatchAuthority, o api.ProjectDispatchOperation) error {
	if o.ID != projectdispatch.ID(a, o.ProjectDispatchRequest) {
		return ErrInvalid
	}
	if o.ExistingThreadID == "" {
		if o.ThreadID != projectdispatch.ThreadID(a, o.WorkItemID) {
			return ErrInvalid
		}
		return nil
	}
	if o.ExistingThreadID != o.ThreadID {
		return ErrConflict
	}
	th, err := s.thread(ctx, tx, a.WorkspaceID, o.ThreadID)
	if err != nil {
		return err
	}
	if th.ProjectID != a.ProjectID || th.ParentConversationID != a.ParentConversationID {
		return ErrForbidden
	}
	return nil
}

func initialDispatchRecord(input api.ProjectDispatchRecord) api.ProjectDispatchRecord {
	now := time.Now().UTC()
	o := &input.Operation
	o.Revision = 1
	o.CancelRequested = false
	o.ApprovedRevision = 0
	o.ApprovedSHA256 = ""
	o.FailureCode = ""
	o.FailureMessage = ""
	o.TurnID = ""
	o.ExecutionGeneration = 0
	o.CreatedAt = now
	o.UpdatedAt = now
	input.Fence = 0
	input.LeaseUntil = time.Time{}
	input.AuthorizedUntil = time.Time{}
	input.AvailableAt = now
	input.AcceptedAt = time.Time{}
	input.PreparationKind = ""
	input.ResumePhase = ""
	input.Commands = nil
	return input
}

func validFrozenDispatchInput(record api.ProjectDispatchRecord) bool {
	in, out := record.Input, record.Operation.ProjectDispatchRequest
	normalized, err := projectdispatch.Normalize(in)
	if err != nil || projectdispatch.InputDigest(normalized) != record.InputSHA256 {
		return false
	}
	return validFrozenDispatchScope(in, out) && validFrozenDispatchContent(in, out)
}

func validFrozenDispatchScope(in, out api.ProjectDispatchRequest) bool {
	return in.WorkspaceID == out.WorkspaceID && in.ProjectID == out.ProjectID && in.ParentConversationID == out.ParentConversationID && in.WorkItemID == out.WorkItemID && in.OperationRevision == out.OperationRevision && in.ExpectedRevision == out.ExpectedRevision
}
func validFrozenDispatchContent(in, out api.ProjectDispatchRequest) bool {
	return in.Objective == out.Objective && in.Context == out.Context && in.Priority == out.Priority && projectdispatch.Hash(in.AcceptanceCriteria) == projectdispatch.Hash(out.AcceptanceCriteria) && projectdispatch.Hash(in.Dependencies) == projectdispatch.Hash(out.Dependencies)
}

type dispatchRuntimeTarget struct {
	OwnerID       string `json:"OwnerID"`
	Kind          string `json:"Kind"`
	EnvironmentID string `json:"EnvironmentID"`
	MachineID     string `json:"MachineID"`
	Generation    uint64 `json:"Generation"`
}

func sanitizeDispatchTarget(raw json.RawMessage, a api.ProjectDispatchAuthority) (json.RawMessage, error) {
	var target dispatchRuntimeTarget
	if decodeSessionObject(raw, &target) != nil || target.OwnerID != "" && target.OwnerID != a.UserID || target.MachineID != "" && target.MachineID != a.MachineID {
		return nil, ErrInvalid
	}
	return json.Marshal(target)
}

type dispatchRunningSourceKey struct{}

func requireDispatchRunningSource(ctx context.Context) bool {
	required, _ := ctx.Value(dispatchRunningSourceKey{}).(bool)
	return required
}
