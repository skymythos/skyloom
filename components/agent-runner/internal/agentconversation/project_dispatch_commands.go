package agentconversation

import (
	"context"
	"database/sql"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/projectdispatch"
)

func (s *Store) claimDispatchPreparation(ctx context.Context, a api.ProjectDispatchAuthority) (any, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err = dispatchAuthority(ctx, tx, a); err != nil {
		return nil, err
	}
	records, err := dispatchRecords(ctx, tx, a)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	for _, v := range records {
		if v.PreparationKind == "" || v.Operation.CancelRequested || v.AvailableAt.After(now) || v.LeaseUntil.After(now) {
			continue
		}
		v.Fence++
		v.LeaseUntil = now.Add(150 * time.Second)
		if err = saveProjectDispatch(ctx, tx, v); err != nil {
			return nil, err
		}
		result := api.ProjectDispatchPreparation{Record: v, Claim: api.ProjectDispatchClaim{AuthorityEpoch: a.Epoch, OperationID: v.Operation.ID, Fence: v.Fence}, Kind: v.PreparationKind}
		return result, tx.Commit()
	}
	return nil, ErrNotFound
}
func dispatchByID(ctx context.Context, tx *sql.Tx, a api.ProjectDispatchAuthority, id string) (api.ProjectDispatchRecord, error) {
	records, err := dispatchRecords(ctx, tx, a)
	if err != nil {
		return api.ProjectDispatchRecord{}, err
	}
	for _, v := range records {
		if v.Operation.ID == id {
			return v, nil
		}
	}
	return api.ProjectDispatchRecord{}, ErrNotFound
}
func validDispatchClaim(v api.ProjectDispatchRecord, claim api.ProjectDispatchClaim, now time.Time) bool {
	return claim.AuthorityEpoch == v.Authority.Epoch && claim.OperationID == v.Operation.ID && claim.Fence != 0 && claim.Fence == v.Fence && v.LeaseUntil.After(now) && !v.Operation.CancelRequested
}
func (s *Store) completeDispatchPreparation(ctx context.Context, c api.ProjectDispatchCommand) (any, error) {
	if c.Prepared == nil {
		return nil, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err = dispatchAuthority(ctx, tx, c.Authority); err != nil {
		return nil, err
	}
	v, err := dispatchByID(ctx, tx, c.Authority, c.Prepared.Claim.OperationID)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if !validDispatchClaim(v, c.Prepared.Claim, now) || v.PreparationKind == "" {
		return nil, ErrConflict
	}
	before := projectdispatch.Hash(v.Operation)
	if err = applyDispatchPreparation(&v, *c.Prepared, now); err != nil {
		return nil, err
	}
	if projectdispatch.Hash(v.Operation) != before {
		v.Operation.Revision++
	}
	v.LeaseUntil = time.Time{}
	if err = saveProjectDispatch(ctx, tx, v); err != nil {
		return nil, err
	}
	return v, tx.Commit()
}
func applyDispatchPreparation(v *api.ProjectDispatchRecord, prepared api.ProjectDispatchPrepared, now time.Time) error {
	switch prepared.Disposition {
	case "allow":
		if v.PreparationKind != "thread" {
			return ErrInvalid
		}
		v.AuthorizedUntil = now.Add(30 * time.Second)
		v.PreparationKind = ""
		v.Operation.FailureCode, v.Operation.FailureMessage = "", ""
	case "awaiting_approval":
		v.Operation.Phase = "awaiting_approval"
		v.PreparationKind = ""
		v.AuthorizedUntil = time.Time{}
	case "retry":
		v.AvailableAt = now.Add(time.Second)
	case "blocked":
		v.Operation.Phase = "blocked"
		v.PreparationKind = ""
		v.AvailableAt = now.Add(5 * time.Second)
		v.Operation.FailureCode = prepared.FailureCode
		v.Operation.FailureMessage = prepared.Message
	default:
		return ErrInvalid
	}
	return nil
}

func (s *Store) mutateDispatch(ctx context.Context, operation string, c api.ProjectDispatchCommand) (any, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err = dispatchAuthority(ctx, tx, c.Authority); err != nil {
		return nil, err
	}
	if operation == api.DispatchStopSource {
		return stopDispatchSource(ctx, tx, c)
	}
	v, commandKey, commandDigest, replay, err := loadDispatchDecision(ctx, tx, c)
	if err != nil {
		return nil, err
	}
	if replay {
		return v, tx.Commit()
	}
	d := *c.Decision
	if dispatchCancelTerminal(operation, v.Operation.Phase) {
		return v, tx.Commit()
	}
	if err = applyDispatchDecision(operation, d, &v); err != nil {
		return nil, err
	}
	if v.Commands == nil {
		v.Commands = map[string]string{}
	}
	v.Commands[commandKey] = commandDigest
	v.Fence++
	v.LeaseUntil = time.Time{}
	v.AuthorizedUntil = time.Time{}
	v.PreparationKind = ""
	v.Operation.Revision++
	v.AvailableAt = time.Now().UTC()
	if err = saveProjectDispatch(ctx, tx, v); err != nil {
		return nil, err
	}
	return v, tx.Commit()
}
func dispatchCancelTerminal(operation, phase string) bool {
	return operation == api.DispatchCancel && projectdispatch.Terminal(phase)
}

func loadDispatchDecision(ctx context.Context, tx *sql.Tx, c api.ProjectDispatchCommand) (api.ProjectDispatchRecord, string, string, bool, error) {
	var empty api.ProjectDispatchRecord
	if c.Decision == nil {
		return empty, "", "", false, ErrInvalid
	}
	d := *c.Decision
	if d.WorkspaceID != c.Authority.WorkspaceID || d.ProjectID != c.Authority.ProjectID || d.ParentConversationID != c.Authority.ParentConversationID {
		return empty, "", "", false, ErrForbidden
	}
	v, err := dispatchRecord(ctx, tx, c.Authority, d.WorkItemID, d.OperationRevision)
	if err != nil {
		return v, "", "", false, err
	}
	key, digest, replay, err := dispatchDecisionReplay(v, d)
	if err != nil || replay {
		return v, key, digest, replay, err
	}
	if v.Operation.Revision != d.ExpectedRevision || v.Operation.RequestSHA256 != d.RequestSHA256 {
		return v, key, digest, false, ErrConflict
	}
	return v, key, digest, false, nil
}

func dispatchDecisionReplay(v api.ProjectDispatchRecord, d api.ProjectDispatchDecision) (string, string, bool, error) {
	digest := projectdispatch.Hash(d)
	key := d.RequestID
	if key == "" {
		key = digest
	}
	if prior, ok := v.Commands[key]; ok {
		if prior != digest {
			return key, digest, false, ErrConflict
		}
		return key, digest, true, nil
	}
	return key, digest, false, nil
}

func applyDispatchDecision(operation string, d api.ProjectDispatchDecision, value *api.ProjectDispatchRecord) error {
	v := value
	if operation == api.DispatchDecide {
		if v.Operation.Phase != "awaiting_approval" {
			return ErrConflict
		}
		switch d.Decision {
		case "approve":
			v.Operation.ApprovedRevision = v.Operation.OperationRevision
			v.Operation.ApprovedSHA256 = v.Operation.RequestSHA256
			v.Operation.Phase = "pending_capacity"
		case "reject":
			v.Operation.Phase = "rejected"
			v.Operation.CancelRequested = true
		default:
			return ErrInvalid
		}
	} else if !projectdispatch.Terminal(v.Operation.Phase) {
		v.Operation.CancelRequested = true
		v.Operation.Phase = "cancel_requested"
	}
	return nil
}

func stopDispatchSource(ctx context.Context, tx *sql.Tx, c api.ProjectDispatchCommand) (any, error) {
	if !validID(c.SourceTurnID) {
		return nil, ErrInvalid
	}
	records, err := dispatchRecords(ctx, tx, c.Authority)
	if err != nil {
		return nil, err
	}
	for _, v := range records {
		if v.SourceTurn != c.SourceTurnID || v.Operation.CancelRequested || projectdispatch.Terminal(v.Operation.Phase) {
			continue
		}
		v.Operation.CancelRequested = true
		v.Operation.Phase = "cancel_requested"
		v.Operation.Revision++
		v.Fence++
		v.LeaseUntil = time.Time{}
		v.PreparationKind = ""
		v.AuthorizedUntil = time.Time{}
		if err = saveProjectDispatch(ctx, tx, v); err != nil {
			return nil, err
		}
	}
	return map[string]bool{"stopped": true}, tx.Commit()
}
func (s *Store) dispatchSources(ctx context.Context, a api.ProjectDispatchAuthority) (any, error) {
	result, err := s.listDispatch(ctx, a)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	sources := []string{}
	for _, v := range result.([]api.ProjectDispatchRecord) {
		if !projectdispatch.Terminal(v.Operation.Phase) && !seen[v.SourceTurn] {
			seen[v.SourceTurn] = true
			sources = append(sources, v.SourceTurn)
		}
	}
	return sources, nil
}
