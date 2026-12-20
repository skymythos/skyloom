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

func (s *Store) dispatchReady(ctx context.Context, tx *sql.Tx, v api.ProjectDispatchRecord) (bool, error) {
	records, err := dispatchRecords(ctx, tx, v.Authority)
	if err != nil {
		return false, err
	}
	if !dispatchPredecessorsReady(records, v.Operation) {
		return false, nil
	}
	current := projectdispatch.Current(records)
	for _, dependency := range v.Operation.Dependencies {
		ready, e := s.dispatchDependencyReady(ctx, tx, v, dependency, current)
		if e != nil || !ready {
			return ready, e
		}
	}
	return true, nil
}
func dispatchPredecessorsReady(records []api.ProjectDispatchRecord, next api.ProjectDispatchOperation) bool {
	for _, prior := range records {
		if prior.Operation.WorkItemID == next.WorkItemID && prior.Operation.OperationRevision < next.OperationRevision && !projectdispatch.Terminal(prior.Operation.Phase) {
			return false
		}
	}
	return true
}
func (s *Store) dispatchDependencyReady(ctx context.Context, tx *sql.Tx, v api.ProjectDispatchRecord, dependency api.WorkItemDependency, current map[string]api.ProjectDispatchRecord) (bool, error) {
	upstream, ok := current[dependency.WorkItemID]
	if !ok {
		return false, nil
	}
	th, err := s.thread(ctx, tx, v.Authority.WorkspaceID, upstream.Operation.ThreadID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if th.ProjectID != v.Authority.ProjectID || th.ParentConversationID != v.Authority.ParentConversationID {
		return false, ErrForbidden
	}
	if upstream.Operation.ExecutionGeneration != th.ExecutionGeneration {
		return false, nil
	}
	state := projectdispatch.DependencyState(v.Operation, dependency, current, map[string]api.Thread{th.ID: th})
	if state.State != "satisfied" {
		return false, nil
	}
	turn, err := s.turn(ctx, tx, v.Authority.WorkspaceID, th.ID, upstream.Operation.TurnID)
	if err != nil {
		return false, err
	}
	return validDispatchDependencyTurn(turn, dependency, th.ExecutionGeneration), nil
}
func validDispatchDependencyTurn(turn api.Turn, dependency api.WorkItemDependency, generation uint64) bool {
	if !turn.ExecutionStopped || turn.WorkItemID != dependency.WorkItemID || turn.RequirementsRevision != dependency.RequirementsRevision || turn.ExecutionGeneration != generation {
		return false
	}
	return dependency.Condition != "execution_succeeded" || turn.Status == "succeeded"
}

// checkDispatchAdmission 在 requests 幂等重放之后和新受理之前执行；后续写入同一事务。
func (s *Store) checkDispatchAdmission(ctx context.Context, tx *sql.Tx, in api.Accept, key string) (*api.ProjectDispatchRecord, error) {
	th, err := s.dispatchAdmissionThread(ctx, tx, in)
	if err != nil || th == nil {
		return nil, err
	}
	authority, err := dispatchAdmissionAuthority(ctx, tx, *th, in.ProjectDispatch)
	if err != nil || authority == nil {
		return nil, err
	}
	v, err := dispatchByID(ctx, tx, *authority, in.ProjectDispatch.OperationID)
	if err != nil {
		return nil, err
	}
	if !validDispatchAcceptClaim(v, *in.ProjectDispatch, in, key, *th) {
		return nil, ErrConflict
	}
	if err = s.authorizeDispatchAdmission(ctx, tx, *authority, v); err != nil {
		return nil, err
	}
	return &v, nil
}
func (s *Store) dispatchAdmissionThread(ctx context.Context, tx *sql.Tx, in api.Accept) (*api.Thread, error) {
	if in.CreateConversation {
		return nil, rejectUnexpectedDispatchClaim(in, false)
	}
	th, err := s.thread(ctx, tx, in.Conversation.WorkspaceID, in.Conversation.ID)
	if errors.Is(err, ErrNotFound) {
		return nil, rejectUnexpectedDispatchClaim(in, true)
	}
	if err != nil {
		return nil, err
	}
	if th.WorkItemID == "" {
		return nil, rejectUnexpectedDispatchClaim(in, false)
	}
	// 人工续轮与 Thread 内协作回执续轮不携带 ProjectDispatch，分别由 UserThreadContinuation 和 consumeCollaborationBatch 校验。
	if (in.UserThreadContinuation != nil || (in.CollaborationBatchID != "" && in.ThreadSourceTurnID == "" && in.ThreadWorkItemID == "" && in.ThreadOperationRevision == 0)) && in.ProjectDispatch == nil {
		return nil, nil
	}
	return &th, nil
}
func rejectUnexpectedDispatchClaim(in api.Accept, rejectWork bool) error {
	if in.ProjectDispatch != nil || rejectWork && in.ThreadWorkItemID != "" {
		return ErrForbidden
	}
	return nil
}

func dispatchAdmissionAuthority(ctx context.Context, tx *sql.Tx, th api.Thread, claim *api.ProjectDispatchClaim) (*api.ProjectDispatchAuthority, error) {
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT document FROM project_dispatch_authorities WHERE workspace=? AND project=? AND parent=?`, th.WorkspaceID, th.ProjectID, th.ParentConversationID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		if claim != nil {
			return nil, ErrForbidden
		}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var authority api.ProjectDispatchAuthority
	if json.Unmarshal(raw, &authority) != nil || claim == nil {
		return nil, ErrForbidden
	}
	return &authority, nil
}
func validDispatchAcceptClaim(v api.ProjectDispatchRecord, claim api.ProjectDispatchClaim, in api.Accept, key string, th api.Thread) bool {
	if !validDispatchClaim(v, claim, time.Now().UTC()) || v.PreparationKind != "admission" || v.Operation.Phase != "submitting" || v.SubmitKey != key {
		return false
	}
	return validDispatchAcceptBinding(v, in, th)
}
func validDispatchAcceptBinding(v api.ProjectDispatchRecord, in api.Accept, th api.Thread) bool {
	return v.Operation.ThreadID == th.ID && v.Operation.WorkItemID == in.ThreadWorkItemID && v.Operation.OperationRevision == in.ThreadOperationRevision && v.SourceTurn == in.ThreadSourceTurnID && th.WorkItemID == v.Operation.WorkItemID && th.OperationRevision == v.Operation.OperationRevision && th.ExecutionGeneration == v.Operation.ExecutionGeneration
}
func (s *Store) authorizeDispatchAdmission(ctx context.Context, tx *sql.Tx, a api.ProjectDispatchAuthority, v api.ProjectDispatchRecord) error {
	parent, err := s.conversation(ctx, tx, a.WorkspaceID, a.ParentConversationID)
	if err != nil {
		return err
	}
	project, err := s.project(ctx, tx, a.WorkspaceID, a.ProjectID, true)
	if err != nil {
		return err
	}
	if project.Archived || !projectMainSession(localProjectScope{parent, project}) {
		return ErrForbidden
	}
	if err = s.checkDispatchSourceMode(ctx, tx, a, v.SourceTurn); err != nil {
		return err
	}
	if !validDispatchAdmissionMode(parent.ActionMode, v.Operation) {
		return ErrForbidden
	}
	ready, err := s.dispatchReady(ctx, tx, v)
	if err != nil {
		return err
	}
	if !ready {
		return ErrConflict
	}
	return nil
}
func (s *Store) checkDispatchSourceMode(ctx context.Context, tx *sql.Tx, a api.ProjectDispatchAuthority, sourceID string) error {
	source, err := s.turn(ctx, tx, a.WorkspaceID, a.ParentConversationID, sourceID)
	if err != nil {
		return err
	}
	if source.Status == "canceled" || source.WorkMode == "plan" || sharedSessionTurn(source) {
		return ErrForbidden
	}
	var raw []byte
	if err = tx.QueryRowContext(ctx, `SELECT document FROM turns WHERE conversation=? ORDER BY ordinal DESC LIMIT 1`, a.ParentConversationID).Scan(&raw); err != nil {
		return err
	}
	var latest api.Turn
	if json.Unmarshal(raw, &latest) != nil || latest.WorkMode == "plan" {
		return ErrForbidden
	}
	return nil
}
func validDispatchAdmissionMode(mode string, o api.ProjectDispatchOperation) bool {
	if mode != "automatic" && mode != "smart_approval" && mode != "confirm_each" {
		return false
	}
	return mode != "confirm_each" || o.ApprovedRevision == o.OperationRevision && o.ApprovedSHA256 == o.RequestSHA256
}

func commitDispatchAcceptance(ctx context.Context, tx *sql.Tx, v *api.ProjectDispatchRecord, turn api.Turn) error {
	if v == nil {
		return nil
	}
	v.Operation.Phase = "accepted"
	v.Operation.TurnID = turn.ID
	v.Operation.Revision++
	v.AcceptedAt = turn.CreatedAt
	v.PreparationKind = ""
	v.LeaseUntil = time.Time{}
	v.AuthorizedUntil = time.Time{}
	return saveProjectDispatch(ctx, tx, *v)
}
