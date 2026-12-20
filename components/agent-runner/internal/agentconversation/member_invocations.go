package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

const (
	maxMemberInvocationResumes = 3
	memberInvocationLeaseTTL   = 30 * time.Second
)

// MemberInvocationRecord 持久保存受管协作成员单次调用的非敏感执行权威状态。
// 严禁写入模型密钥、下载令牌、Git 凭据或 MCP 私密环境变量。
type MemberInvocationRecord struct {
	InvocationID             string                `json:"invocationId"`
	ExecutionID              string                `json:"executionId"`
	WorkspaceID              string                `json:"workspaceId"`
	ConversationID           string                `json:"conversationId"`
	ParentTurnID             string                `json:"parentTurnId"`
	MemberID                 string                `json:"memberId"`
	RoleReleaseRef           string                `json:"roleReleaseRef"`
	RequestDigest            string                `json:"requestDigest"`
	NativeSessionID          string                `json:"nativeSessionId,omitempty"`
	ProfileDigest            string                `json:"profileDigest,omitempty"`
	CapabilitySnapshotDigest string                `json:"capabilitySnapshotDigest,omitempty"`
	State                    string                `json:"state"`
	Result                   managedrole.Execution `json:"result"`
	ResumePending            bool                  `json:"resumePending,omitempty"`
	CancelRequested          bool                  `json:"cancelRequested,omitempty"`
	NoFutureAccept           bool                  `json:"noFutureAccept,omitempty"`
	ResumeCount              int                   `json:"resumeCount,omitempty"`
	Fence                    uint64                `json:"fence,omitempty"`
	LeaseUntil               time.Time             `json:"leaseUntil,omitzero"`
	Revision                 uint64                `json:"revision"`
	UpdatedAt                time.Time             `json:"updatedAt"`
}

// HasConversation reports whether a non-deleted conversation exists in the store.
func (s *Store) HasConversation(ctx context.Context, ws, conv string) bool {
	if s == nil || s.db == nil || !validID(ws) || !validID(conv) {
		return false
	}
	var exists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM conversations WHERE id=? AND workspace=? AND deleted=0)`, conv, ws).Scan(&exists)
	return err == nil && exists
}

// SaveMemberInvocation upserts a member invocation record and advances its revision.
func (s *Store) SaveMemberInvocation(ctx context.Context, record MemberInvocationRecord) error {
	if !s.validSaveMemberRecord(record) {
		return ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	existing, found, err := loadMemberInvocationByExecution(ctx, tx, record.ExecutionID)
	if err != nil {
		return err
	}
	if err = mergeExistingMemberInvocation(&record, existing, found); err != nil {
		return err
	}
	record.UpdatedAt = time.Now().UTC()
	if err = saveMemberInvocationTx(ctx, tx, record); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) validSaveMemberRecord(r MemberInvocationRecord) bool {
	return s != nil && s.db != nil && validID(r.InvocationID) && validID(r.ExecutionID) &&
		validID(r.WorkspaceID) && validID(r.ConversationID) && validID(r.MemberID)
}

func mergeExistingMemberInvocation(record *MemberInvocationRecord, existing MemberInvocationRecord, found bool) error {
	if !found {
		if record.Revision == 0 {
			record.Revision = 1
		}
		return nil
	}
	if existing.WorkspaceID != record.WorkspaceID || existing.ConversationID != record.ConversationID || existing.InvocationID != record.InvocationID {
		return ErrConflict
	}
	if existing.CancelRequested {
		record.CancelRequested = true
	}
	if record.NativeSessionID == "" {
		record.NativeSessionID = existing.NativeSessionID
	}
	record.ResumeCount = max(record.ResumeCount, existing.ResumeCount)
	record.Fence = max(record.Fence, existing.Fence)
	if record.Revision <= existing.Revision {
		record.Revision = existing.Revision + 1
	}
	return nil
}

// MemberInvocationByExecution reads a member invocation record scoped to workspace and conversation.
func (s *Store) MemberInvocationByExecution(ctx context.Context, ws, conv, executionID string) (MemberInvocationRecord, bool, error) {
	if !validMemberLookupArgs(s, ws, conv, executionID) {
		return MemberInvocationRecord{}, false, nil
	}
	record, found, err := loadMemberInvocationByExecution(ctx, s.db, executionID)
	if err != nil || !found {
		return MemberInvocationRecord{}, false, err
	}
	if record.WorkspaceID != ws || record.ConversationID != conv {
		return MemberInvocationRecord{}, false, ErrConflict
	}
	return record, true, nil
}

// MemberInvocationByID reads a member invocation record by its invocation ID.
func (s *Store) MemberInvocationByID(ctx context.Context, invocationID string) (MemberInvocationRecord, bool, error) {
	if s == nil || s.db == nil || !validID(invocationID) {
		return MemberInvocationRecord{}, false, nil
	}
	return loadMemberInvocationByID(ctx, s.db, invocationID)
}

func validMemberLookupArgs(s *Store, a, b, c string) bool {
	return s != nil && s.db != nil && validID(a) && validID(b) && validID(c)
}

// MarkMemberInvocationInterrupted marks an active invocation with a persisted native session
// for cross-restart resumption when the Runner shuts down gracefully.
func (s *Store) MarkMemberInvocationInterrupted(ctx context.Context, executionID string) error {
	if s == nil || s.db == nil || !validID(executionID) {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	record, found, err := loadMemberInvocationByExecution(ctx, tx, executionID)
	if err != nil || !found || !canInterruptMemberRecord(record) {
		return err
	}
	applyMemberInterruption(&record, time.Now().UTC())
	if err = saveMemberInvocationTx(ctx, tx, record); err != nil {
		return err
	}
	return tx.Commit()
}

func canInterruptMemberRecord(r MemberInvocationRecord) bool {
	return isResumableMemberState(r.State) && !r.CancelRequested && strings.TrimSpace(r.NativeSessionID) != ""
}

// CancelMemberInvocation records cancellation intent and, when inactive, converges the record to cancelled.
func (s *Store) CancelMemberInvocation(ctx context.Context, ws, conv, executionID string, inactive bool) (MemberInvocationRecord, bool, error) {
	if !validMemberLookupArgs(s, ws, conv, executionID) {
		return MemberInvocationRecord{}, false, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return MemberInvocationRecord{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	record, found, err := loadMemberInvocationByExecution(ctx, tx, executionID)
	if err != nil || !found {
		return MemberInvocationRecord{}, false, err
	}
	if record.WorkspaceID != ws || record.ConversationID != conv {
		return MemberInvocationRecord{}, false, ErrForbidden
	}
	applyMemberCancellation(&record, inactive, time.Now().UTC())
	if err = saveMemberInvocationTx(ctx, tx, record); err != nil {
		return MemberInvocationRecord{}, false, err
	}
	return record, true, tx.Commit()
}

func applyMemberCancellation(record *MemberInvocationRecord, inactive bool, now time.Time) {
	record.CancelRequested = true
	record.ResumePending = false
	record.LeaseUntil = time.Time{}
	if inactive && isResumableMemberState(record.State) {
		record.State = "cancelled"
		record.Result = managedrole.Execution{
			ExecutionID: record.ExecutionID,
			State:       managedrole.StateFailed,
			ErrorCode:   "cancelled",
		}
	}
	record.Revision++
	record.UpdatedAt = now
}

// ConsumeMemberInvocationResume atomically transitions a pending resume back to working.
func (s *Store) ConsumeMemberInvocationResume(ctx context.Context, ws, conv, invocationID, requestDigest string) (MemberInvocationRecord, bool, error) {
	if !validMemberLookupArgs(s, ws, conv, invocationID) {
		return MemberInvocationRecord{}, false, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return MemberInvocationRecord{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	record, found, err := loadMemberInvocationByID(ctx, tx, invocationID)
	if err != nil || !found {
		return MemberInvocationRecord{}, false, err
	}
	if !canConsumeMemberResume(record, ws, conv, requestDigest) {
		return MemberInvocationRecord{}, false, ErrConflict
	}
	applyConsumedMemberResume(&record, time.Now().UTC())
	if err = saveMemberInvocationTx(ctx, tx, record); err != nil {
		return MemberInvocationRecord{}, false, err
	}
	return record, true, tx.Commit()
}

func canConsumeMemberResume(r MemberInvocationRecord, ws, conv, digest string) bool {
	if r.WorkspaceID != ws || r.ConversationID != conv || r.RequestDigest != digest {
		return false
	}
	return r.ResumePending && !r.CancelRequested && strings.TrimSpace(r.NativeSessionID) != "" && r.ResumeCount < maxMemberInvocationResumes
}

func applyConsumedMemberResume(record *MemberInvocationRecord, now time.Time) {
	record.ResumePending = false
	record.LeaseUntil = time.Time{}
	record.ResumeCount++
	record.State = "working"
	record.Result = managedrole.Execution{ExecutionID: record.ExecutionID, State: managedrole.StateWorking}
	record.Revision++
	record.UpdatedAt = now
}

// ClaimMemberInvocationResumes claims due resumable member invocations with a fenced lease.
func (s *Store) ClaimMemberInvocationResumes(ctx context.Context, now time.Time) ([]api.MemberInvocationResumeClaim, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	candidates, err := queryMemberInvocationRecords(ctx, tx,
		`SELECT m.document FROM member_invocations m
		 JOIN conversations c ON c.id=m.conversation
		 WHERE c.deleted=0 AND m.resume_pending=1 AND m.state IN ('queued','working','input_required')
		 ORDER BY m.updated_at ASC, m.invocation_id ASC LIMIT 32`,
	)
	if err != nil {
		return nil, err
	}
	claims := make([]api.MemberInvocationResumeClaim, 0, len(candidates))
	for _, rec := range candidates {
		if !claimableMemberRecord(rec, now) {
			continue
		}
		claim := leaseMemberResumeRecord(&rec, now)
		if err = saveMemberInvocationTx(ctx, tx, rec); err != nil {
			return nil, err
		}
		claims = append(claims, claim)
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return claims, nil
}

func claimableMemberRecord(rec MemberInvocationRecord, now time.Time) bool {
	if rec.CancelRequested || strings.TrimSpace(rec.NativeSessionID) == "" || rec.ResumeCount >= maxMemberInvocationResumes {
		return false
	}
	return rec.LeaseUntil.IsZero() || !now.Before(rec.LeaseUntil)
}

func leaseMemberResumeRecord(rec *MemberInvocationRecord, now time.Time) api.MemberInvocationResumeClaim {
	rec.Fence++
	rec.LeaseUntil = now.Add(memberInvocationLeaseTTL)
	rec.Revision++
	rec.UpdatedAt = now
	return api.MemberInvocationResumeClaim{
		InvocationID:   rec.InvocationID,
		ExecutionID:    rec.ExecutionID,
		WorkspaceID:    rec.WorkspaceID,
		ConversationID: rec.ConversationID,
		ParentTurnID:   rec.ParentTurnID,
		MemberID:       rec.MemberID,
		Fence:          rec.Fence,
	}
}

func (s *Store) recoverMemberInvocations(ctx context.Context) error {
	records, err := queryMemberInvocationRecords(ctx, s.db, `SELECT document FROM member_invocations WHERE state IN ('queued','working','input_required')`)
	if err != nil || len(records) == 0 {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UTC()
	for _, rec := range records {
		if !applyMemberRecovery(&rec, now) {
			continue
		}
		if err = saveMemberInvocationTx(ctx, tx, rec); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func queryMemberInvocationRecords(ctx context.Context, q queryer, query string, args ...any) ([]MemberInvocationRecord, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var records []MemberInvocationRecord
	for rows.Next() {
		var raw []byte
		var rec MemberInvocationRecord
		if scanErr := rows.Scan(&raw); scanErr != nil || json.Unmarshal(raw, &rec) != nil {
			return nil, ErrInvalid
		}
		records = append(records, rec)
	}
	return records, rows.Err()
}

func (s *Store) hasRecoverableDirectMemberTurn(ctx context.Context, ws, conv, turnID string) (bool, error) {
	var action string
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(json_extract(m.document,'$.action'),'')
		 FROM turns t JOIN messages m ON m.id=json_extract(t.document,'$.messageId') AND m.conversation=t.conversation
		 WHERE t.id=? AND t.conversation=?`, turnID, conv,
	).Scan(&action)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil || action != "role_agent_dispatch" {
		return false, err
	}
	var count int
	err = s.db.QueryRowContext(ctx,
		`SELECT count(*) FROM member_invocations
		 WHERE workspace=? AND conversation=? AND parent_turn_id=? AND resume_pending=1`,
		ws, conv, turnID,
	).Scan(&count)
	return count > 0, err
}

func applyMemberRecovery(rec *MemberInvocationRecord, now time.Time) bool {
	if rec.CancelRequested {
		rec.State = "cancelled"
		rec.ResumePending = false
		rec.LeaseUntil = time.Time{}
		rec.Result = managedrole.Execution{ExecutionID: rec.ExecutionID, State: managedrole.StateFailed, ErrorCode: "cancelled"}
		rec.Revision++
		rec.UpdatedAt = now
		return true
	}
	if strings.TrimSpace(rec.NativeSessionID) == "" {
		return false
	}
	applyMemberInterruption(rec, now)
	return true
}

func applyMemberInterruption(rec *MemberInvocationRecord, now time.Time) {
	if rec.ResumeCount >= maxMemberInvocationResumes {
		rec.State = "failed"
		rec.ResumePending = false
		rec.LeaseUntil = time.Time{}
		rec.Result = managedrole.Execution{ExecutionID: rec.ExecutionID, State: managedrole.StateFailed, ErrorCode: "member_resume_budget_exhausted"}
	} else {
		rec.ResumePending = true
		rec.LeaseUntil = time.Time{}
	}
	rec.Revision++
	rec.UpdatedAt = now
}

func isResumableMemberState(state string) bool {
	return state == "queued" || state == "working" || state == "input_required"
}

func loadMemberInvocationByExecution(ctx context.Context, q queryer, executionID string) (MemberInvocationRecord, bool, error) {
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT document FROM member_invocations WHERE execution_id=?`, executionID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return MemberInvocationRecord{}, false, nil
	}
	if err != nil {
		return MemberInvocationRecord{}, false, err
	}
	var record MemberInvocationRecord
	if json.Unmarshal(raw, &record) != nil {
		return MemberInvocationRecord{}, false, ErrInvalid
	}
	return record, true, nil
}

func loadMemberInvocationByID(ctx context.Context, q queryer, invocationID string) (MemberInvocationRecord, bool, error) {
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT document FROM member_invocations WHERE invocation_id=?`, invocationID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return MemberInvocationRecord{}, false, nil
	}
	if err != nil {
		return MemberInvocationRecord{}, false, err
	}
	var record MemberInvocationRecord
	if json.Unmarshal(raw, &record) != nil {
		return MemberInvocationRecord{}, false, ErrInvalid
	}
	return record, true, nil
}

func saveMemberInvocationTx(ctx context.Context, tx *sql.Tx, record MemberInvocationRecord) error {
	pending := 0
	if record.ResumePending {
		pending = 1
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO member_invocations(
			invocation_id,execution_id,workspace,conversation,parent_turn_id,member_id,role_release_ref,
			request_digest,native_session_id,state,result_json,resume_pending,revision,updated_at,document
		) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(invocation_id) DO UPDATE SET
			native_session_id=excluded.native_session_id,
			state=excluded.state,
			result_json=excluded.result_json,
			resume_pending=excluded.resume_pending,
			revision=excluded.revision,
			updated_at=excluded.updated_at,
			document=excluded.document`,
		record.InvocationID, record.ExecutionID, record.WorkspaceID, record.ConversationID,
		record.ParentTurnID, record.MemberID, record.RoleReleaseRef, record.RequestDigest,
		record.NativeSessionID, record.State, encode(record.Result), pending, record.Revision,
		record.UpdatedAt.UnixNano(), encode(record),
	)
	return err
}
