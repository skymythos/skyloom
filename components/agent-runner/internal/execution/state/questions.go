package state

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

var (
	ErrQuestionNotFound = errors.New("workflow question not found")
	ErrQuestionConflict = errors.New("workflow question revision or execution conflict")
)

// QuestionScopeActive 在与问题写入相同的事务内校验代次与 attempt。
// 输入旧 generation 或已结束 attempt 返回冲突；不会把回答投递给重试后的节点。
func questionScopeActive(ctx context.Context, tx *sql.Tx, workspace string, scope uq.TaskScope) (dagrun.Snapshot, error) {
	var raw []byte
	var running bool
	err := tx.QueryRowContext(ctx, `SELECT snapshot_json, running FROM executions WHERE task_id=? AND workspace_id=?`, scope.TaskID, workspace).Scan(&raw, &running)
	if errors.Is(err, sql.ErrNoRows) {
		return dagrun.Snapshot{}, ErrExecutionNotFound
	}
	if err != nil {
		return dagrun.Snapshot{}, err
	}
	var snapshot dagrun.Snapshot
	if err = json.Unmarshal(raw, &snapshot); err != nil {
		return snapshot, err
	}
	if !running || snapshot.Status != dagrun.TaskRunning || snapshot.ExecutionGeneration != scope.ExecutionGeneration {
		return snapshot, ErrQuestionConflict
	}
	for _, stage := range snapshot.WorkNodes {
		if stage.ID == scope.WorkNodeID && max(stage.Attempt, 1) == scope.Attempt && stage.Status == dagrun.StageRunning {
			return snapshot, nil
		}
	}
	return snapshot, ErrQuestionConflict
}

// CreateTaskQuestion 持久化后才暴露给界面。相同 source-call 的重试复用原问题，
// 不同 schema/message 使用同一 ID 则冲突；问题不设置墙钟过期时间。
func (s *Store) CreateTaskQuestion(ctx context.Context, q uq.Question) (uq.Question, error) {
	if q.TaskScope == nil || q.ID == "" || q.WorkspaceID == "" || q.Message == "" || len(q.Message) > uq.MaxMessageJSONBytes || uq.ValidateSchema(q.Schema) != nil {
		return uq.Question{}, uq.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return uq.Question{}, err
	}
	defer tx.Rollback()
	snapshot, err := questionScopeActive(ctx, tx, q.WorkspaceID, *q.TaskScope)
	if err != nil {
		return uq.Question{}, err
	}
	var raw []byte
	err = tx.QueryRowContext(ctx, `SELECT question_json FROM task_questions WHERE task_id=? AND id=?`, q.TaskScope.TaskID, q.ID).Scan(&raw)
	if err == nil {
		var old uq.Question
		if err = json.Unmarshal(raw, &old); err != nil {
			return old, err
		}
		if old.Message != q.Message || !bytes.Equal(old.Schema, q.Schema) || old.TaskScope == nil || *old.TaskScope != *q.TaskScope || old.WaitState == uq.WaitInterrupted {
			return uq.Question{}, ErrQuestionConflict
		}
		return old, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return uq.Question{}, err
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM task_questions WHERE task_id=?`, q.TaskScope.TaskID).Scan(&count); err != nil {
		return uq.Question{}, err
	}
	if count >= 64 {
		return uq.Question{}, uq.ErrInvalid
	}
	q.UserID = snapshot.CreatedByUserID
	q.State, q.WaitState, q.DeliveryState, q.Revision = uq.StatePending, uq.WaitWaiting, uq.DeliveryPending, 1
	q.CreatedAt = time.Now().UTC()
	raw, err = json.Marshal(q)
	if err != nil {
		return uq.Question{}, err
	}
	if err = questionPayloadBudget(ctx, tx, q.TaskScope.TaskID, "", len(raw)); err != nil {
		return uq.Question{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO task_questions(task_id,workspace_id,id,question_json) VALUES(?,?,?,?)`, q.TaskScope.TaskID, q.WorkspaceID, q.ID, raw)
	if err != nil {
		return uq.Question{}, err
	}
	if err = tx.Commit(); err != nil {
		return uq.Question{}, err
	}
	return q, nil
}

// ListTaskQuestions 读取持久化问题历史；数据库故障不会被转为空列表。
func (s *Store) ListTaskQuestions(ctx context.Context, workspace, task string) ([]uq.Question, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT question_json FROM task_questions WHERE task_id=? AND workspace_id=? ORDER BY rowid`, task, workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	questions := make([]uq.Question, 0)
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		var q uq.Question
		if err = json.Unmarshal(raw, &q); err != nil {
			return nil, err
		}
		questions = append(questions, q)
	}
	return questions, rows.Err()
}

type questionReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// GetTaskQuestion 只读取指定问题，避免每个等待轮询重复解码整份历史。
func (s *Store) GetTaskQuestion(ctx context.Context, workspace, task, id string) (uq.Question, error) {
	return readTaskQuestion(ctx, s.db, workspace, task, id)
}

func readTaskQuestion(ctx context.Context, tx questionReader, workspace, task, id string) (uq.Question, error) {
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT question_json FROM task_questions WHERE task_id=? AND workspace_id=? AND id=?`, task, workspace, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return uq.Question{}, ErrQuestionNotFound
	}
	if err != nil {
		return uq.Question{}, err
	}
	var q uq.Question
	err = json.Unmarshal(raw, &q)
	return q, err
}

func saveTaskQuestion(ctx context.Context, tx *sql.Tx, q uq.Question) error {
	raw, err := json.Marshal(q)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE task_questions SET question_json=? WHERE task_id=? AND id=?`, raw, q.TaskScope.TaskID, q.ID)
	return err
}

// RespondTaskQuestion 只记录用户决定，不宣称运行端已经消费。
// 相同幂等键及内容可重试；旧版本、已中断或不同执行尝试一律不修改答案。
func (s *Store) RespondTaskQuestion(ctx context.Context, workspace, user string, scope uq.TaskScope, in uq.RespondRequest) (uq.Question, error) {
	if uq.ValidateRespond(in) != nil || user == "" {
		return uq.Question{}, uq.ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return uq.Question{}, err
	}
	defer tx.Rollback()
	q, err := readTaskQuestion(ctx, tx, workspace, scope.TaskID, in.QuestionID)
	if err != nil {
		return q, err
	}
	if q.TaskScope == nil || *q.TaskScope != scope {
		return q, ErrQuestionConflict
	}
	content, _ := json.Marshal(struct {
		User    string
		Request uq.RespondRequest
	}{user, in})
	digest := fmt.Sprintf("%x", sha256.Sum256(content))
	var key, hash string
	if err = tx.QueryRowContext(ctx, `SELECT response_key,response_hash FROM task_questions WHERE task_id=? AND id=?`, scope.TaskID, in.QuestionID).Scan(&key, &hash); err != nil {
		return q, err
	}
	if key == in.IdempotencyKey {
		if hash == digest {
			return q, nil
		}
		return q, ErrQuestionConflict
	}
	if _, err = questionScopeActive(ctx, tx, workspace, scope); err != nil {
		return q, err
	}
	if q.State != uq.StatePending || q.WaitState != uq.WaitWaiting || q.Revision != in.ExpectedRevision {
		return q, ErrQuestionConflict
	}
	switch in.Action {
	case uq.ActionAccept:
		if uq.ValidateAnswers(q.Schema, in.Answers) != nil {
			return q, uq.ErrInvalid
		}
		q.State = uq.StateAnswered
		q.Answers = append(json.RawMessage(nil), in.Answers...)
	case uq.ActionDecline:
		q.State = uq.StateDeclined
	case uq.ActionCancel:
		q.State = uq.StateCancelled
	}
	now := time.Now().UTC()
	q.AnsweredAt = &now
	q.AnsweredByUserID = user
	q.Revision++
	raw, marshalErr := json.Marshal(q)
	if marshalErr != nil {
		return q, marshalErr
	}
	if err = questionPayloadBudget(ctx, tx, scope.TaskID, q.ID, len(raw)); err != nil {
		return q, err
	}
	if err = saveTaskQuestion(ctx, tx, q); err != nil {
		return q, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE task_questions SET response_key=?,response_hash=? WHERE task_id=? AND id=?`, in.IdempotencyKey, digest, scope.TaskID, in.QuestionID); err != nil {
		return q, err
	}
	if err = tx.Commit(); err != nil {
		return q, err
	}
	return q, nil
}

// SetTaskQuestionWait 保存原等待调用的接收回执或中断事实。returned 仅可从已回答状态
// 进入；进程/节点退出保存 interrupted，不因答案已保存就伪称继续执行。
func (s *Store) SetTaskQuestionWait(ctx context.Context, workspace, task, id, wait, reason string) (uq.Question, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return uq.Question{}, err
	}
	defer tx.Rollback()
	q, err := readTaskQuestion(ctx, tx, workspace, task, id)
	if err != nil {
		return q, err
	}
	if q.WaitState != uq.WaitWaiting {
		return q, nil
	}
	if wait != uq.WaitReturned && wait != uq.WaitInterrupted {
		return q, uq.ErrInvalid
	}
	if wait == uq.WaitReturned {
		if q.State == uq.StatePending {
			return q, ErrQuestionConflict
		}
		if _, err = questionScopeActive(ctx, tx, workspace, *q.TaskScope); err != nil {
			return q, err
		}
		now := time.Now().UTC()
		q.DeliveredAt = &now
		q.DeliveryState = uq.DeliveryAccepted
	}
	q.WaitState = wait
	q.WaitReason = reason
	q.Revision++
	if wait == uq.WaitInterrupted && q.State == uq.StatePending {
		q.State = uq.StateCancelled
	}
	if err = saveTaskQuestion(ctx, tx, q); err != nil {
		return q, err
	}
	if err = tx.Commit(); err != nil {
		return q, err
	}
	return q, nil
}

// InterruptTaskQuestionWaits 在 Runner 重启后清理已不存在的调用，保留所有历史答案。
func (s *Store) InterruptTaskQuestionWaits(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT workspace_id,task_id,id FROM task_questions WHERE json_extract(question_json,'$.waitState')='waiting'`)
	if err != nil {
		return err
	}
	var ids [][3]string
	for rows.Next() {
		var id [3]string
		if err = rows.Scan(&id[0], &id[1], &id[2]); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err = s.SetTaskQuestionWait(ctx, id[0], id[1], id[2], uq.WaitInterrupted, "runtime_restarted"); err != nil {
			return err
		}
	}
	return nil
}

// RestoreTaskQuestions 只导入冻结快照中的问题历史，永不恢复旧内存等待。
// archive 的 task/workspace/generation 不匹配时整个问题事务回滚。
func (s *Store) RestoreTaskQuestions(ctx context.Context, snapshot dagrun.Snapshot) error {
	if len(snapshot.Questions) > 64 {
		return uq.ErrInvalid
	}
	if err := ValidateTaskQuestionHistory(snapshot); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range snapshot.Questions {
		if q.WaitState == uq.WaitWaiting {
			q.WaitState = uq.WaitInterrupted
			q.WaitReason = "runtime_restored"
			q.Revision++
			if q.State == uq.StatePending {
				q.State = uq.StateCancelled
			}
		}
		raw, err := json.Marshal(q)
		if err != nil {
			return err
		}
		if err = questionPayloadBudget(ctx, tx, snapshot.TaskID, "", len(raw)); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO task_questions(task_id,workspace_id,id,question_json) VALUES(?,?,?,?)`, snapshot.TaskID, snapshot.WorkspaceID, q.ID, raw); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// 留出回执与取消字段余量，避免累计问答让 task projection 超出传输预算。
func questionPayloadBudget(ctx context.Context, tx *sql.Tx, task, replaceID string, size int) error {
	var total int
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(sum(length(question_json)),0) FROM task_questions WHERE task_id=? AND id<>?`, task, replaceID).Scan(&total); err != nil {
		return err
	}
	if total+size > (2<<20)-(128<<10) {
		return uq.ErrInvalid
	}
	return nil
}

// ValidateTaskQuestionHistory 在导入产生任何持久化副作用前检查来源绑定与容量。
func ValidateTaskQuestionHistory(snapshot dagrun.Snapshot) error {
	if len(snapshot.Questions) > 64 {
		return uq.ErrInvalid
	}
	seen := map[string]bool{}
	total := 0
	for _, q := range snapshot.Questions {
		if q.ID == "" || q.WorkspaceID != snapshot.WorkspaceID || q.TaskScope == nil || q.TaskScope.TaskID != snapshot.TaskID || q.TaskScope.ExecutionGeneration < 1 || q.TaskScope.ExecutionGeneration > snapshot.ExecutionGeneration || q.TaskScope.Attempt < 1 || uq.ValidateSchema(q.Schema) != nil {
			return uq.ErrInvalid
		}
		if q.Revision == 0 || q.Message == "" || len(q.Message) > uq.MaxMessageJSONBytes {
			return uq.ErrInvalid
		}
		switch q.State {
		case uq.StatePending, uq.StateAnswered, uq.StateDeclined, uq.StateCancelled, uq.StateTimedOut:
		default:
			return uq.ErrInvalid
		}
		switch q.WaitState {
		case uq.WaitWaiting, uq.WaitReturned, uq.WaitInterrupted:
		default:
			return uq.ErrInvalid
		}
		if q.State == uq.StateAnswered && uq.ValidateAnswers(q.Schema, q.Answers) != nil {
			return uq.ErrInvalid
		}
		if q.State == uq.StatePending && q.WaitState == uq.WaitReturned {
			return uq.ErrInvalid
		}
		known := false
		for _, node := range snapshot.WorkNodes {
			if node.ID == q.TaskScope.WorkNodeID {
				known = true
				break
			}
		}
		if !known {
			return uq.ErrInvalid
		}

		if seen[q.ID] {
			return uq.ErrInvalid
		}
		seen[q.ID] = true
		raw, err := json.Marshal(q)
		if err != nil {
			return err
		}
		total += len(raw)
		if total > (2<<20)-(128<<10) {
			return uq.ErrInvalid
		}
	}
	return nil
}
