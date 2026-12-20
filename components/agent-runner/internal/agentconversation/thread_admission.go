package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type threadAdmissionIdentity struct {
	WorkItemID        string `json:"workItemId"`
	OperationRevision uint64 `json:"operationRevision"`
}
type threadAdmissionClosure struct {
	threadAdmissionIdentity
	ExecutionGeneration uint64 `json:"executionGeneration"`
}
type threadAdmissionClosed struct {
	threadAdmissionClosure
	Closed     bool            `json:"closed"`
	Acceptance *api.Acceptance `json:"acceptance"`
}

// closeThreadAdmission 先按稳定key读取历史；同身份重放不受当前换代影响。
// 新封闭必须匹配当前代次，保存历史generation，防止旧key成为当前取消证据。
func (s *Store) closeThreadAdmission(ctx context.Context, q api.Request) (any, error) {
	var in threadAdmissionIdentity
	if json.Unmarshal(q.Value, &in) != nil || q.IdempotencyKey == "" {
		return nil, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	th, err := s.requestedThread(ctx, tx, q)
	if err != nil {
		return nil, err
	}
	closure, replay, err := existingThreadClosure(ctx, tx, q, th.ID, in)
	if err != nil {
		return nil, err
	}
	if !replay {
		closure, err = persistThreadClosure(ctx, tx, q, th, in)
		if err != nil {
			return nil, err
		}
	}
	th.WorkItemID, th.OperationRevision, th.ExecutionGeneration = closure.WorkItemID, closure.OperationRevision, closure.ExecutionGeneration
	accepted, err := closedThreadAcceptance(ctx, tx, q, th)
	if err != nil {
		return nil, err
	}
	return threadAdmissionClosed{closure, true, accepted}, tx.Commit()
}
func existingThreadClosure(ctx context.Context, tx *sql.Tx, q api.Request, thread string, in threadAdmissionIdentity) (threadAdmissionClosure, bool, error) {
	var raw []byte
	var savedThread string
	var closure threadAdmissionClosure
	err := tx.QueryRowContext(ctx, `SELECT thread,document FROM thread_admission_closures WHERE workspace=? AND key=?`, q.WorkspaceID, q.IdempotencyKey).Scan(&savedThread, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return closure, false, nil
	}
	if err != nil {
		return closure, false, err
	}
	if json.Unmarshal(raw, &closure) != nil {
		return closure, false, ErrInvalid
	}
	if savedThread != thread || closure.threadAdmissionIdentity != in {
		return closure, false, ErrConflict
	}
	return closure, true, nil
}
func checkThreadAdmission(ctx context.Context, q queryer, workspace, key string) error {
	var count int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM thread_admission_closures WHERE workspace=? AND key=?`, workspace, key).Scan(&count)
	if err != nil {
		return err
	}
	if count > 0 {
		return ErrConflict
	}
	return nil
}
func closedThreadAcceptance(ctx context.Context, tx *sql.Tx, q api.Request, thread api.Thread) (*api.Acceptance, error) {
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT response FROM requests WHERE workspace=? AND key=?`, q.WorkspaceID, q.IdempotencyKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var accepted api.Acceptance
	if json.Unmarshal(raw, &accepted) != nil {
		return nil, ErrInvalid
	}
	if !matchingClosedThreadAcceptance(accepted, thread) {
		return nil, ErrConflict
	}
	return &accepted, nil
}
func matchingClosedThreadAcceptance(accepted api.Acceptance, thread api.Thread) bool {
	return accepted.Conversation.ID == thread.ID && accepted.Turn.WorkItemID == thread.WorkItemID && accepted.Turn.ExecutionGeneration == thread.ExecutionGeneration
}

func persistThreadClosure(ctx context.Context, tx *sql.Tx, q api.Request, th api.Thread, in threadAdmissionIdentity) (threadAdmissionClosure, error) {
	closure := threadAdmissionClosure{in, th.ExecutionGeneration}
	if th.WorkItemID != in.WorkItemID || th.OperationRevision != in.OperationRevision || in.WorkItemID == "" {
		return closure, ErrConflict
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO thread_admission_closures(workspace,key,thread,document) VALUES(?,?,?,?) ON CONFLICT(workspace,key) DO NOTHING`, q.WorkspaceID, q.IdempotencyKey, th.ID, encode(closure))
	if err != nil {
		return closure, err
	}
	closure, _, err = existingThreadClosure(ctx, tx, q, th.ID, in)
	return closure, err
}
