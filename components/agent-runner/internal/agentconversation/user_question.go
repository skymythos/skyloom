package agentconversation

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

func (s *Store) question(ctx context.Context, q queryer, ws, conv, id string) (uq.Question, error) {
	if !validID(ws) || !validID(conv) || !validID(id) {
		return uq.Question{}, ErrInvalid
	}
	if _, err := s.conversation(ctx, q, ws, conv); err != nil {
		return uq.Question{}, err
	}
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT document FROM user_questions WHERE id=? AND workspace=? AND conversation=?`, id, ws, conv).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return uq.Question{}, ErrNotFound
	}
	if err != nil {
		return uq.Question{}, err
	}
	var out uq.Question
	if json.Unmarshal(raw, &out) != nil || out.UserID != s.owner {
		return uq.Question{}, ErrForbidden
	}
	return out, nil
}

func (s *Store) questionEvent(ctx context.Context, tx *sql.Tx, question uq.Question) error {
	turn, err := s.turn(ctx, tx, question.WorkspaceID, question.ConversationID, question.ParentTurnID)
	if err != nil {
		return err
	}
	e := api.Event{TurnID: turn.ID, Sequence: turn.NextEventSequence, Type: "question.updated", Data: encode(question), OccurredAt: time.Now().UTC()}
	turn.NextEventSequence++
	turn.UpdatedAt = e.OccurredAt
	if _, err = appendEvent(ctx, tx, question.ConversationID, e); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE turns SET document=? WHERE id=?`, encode(turn), turn.ID)
	return err
}

func (s *Store) resolveQuestionParent(ctx context.Context, tx *sql.Tx, in uq.CreateRequest) (string, error) {
	if in.MemberID == "" {
		turn, err := s.turn(ctx, tx, in.WorkspaceID, in.ConversationID, in.TurnID)
		if err != nil {
			return "", err
		}
		if turn.Status != "running" {
			return "", ErrConflict
		}
		return in.TurnID, nil
	}
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT document FROM collaboration WHERE id=? AND conversation=? AND kind='member'`, in.MemberID, in.ConversationID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrForbidden
	}
	if err != nil {
		return "", err
	}
	var member struct {
		UserID         string `json:"userId"`
		WorkspaceID    string `json:"workspaceId"`
		ConversationID string `json:"conversationId"`
		ExecutionID    string `json:"executionId"`
		ParentTurnID   string `json:"_invocationTurnId"`
		Status         string `json:"status"`
	}
	if json.Unmarshal(raw, &member) != nil || member.UserID != s.owner || member.WorkspaceID != in.WorkspaceID || member.ConversationID != in.ConversationID || member.ExecutionID != in.TurnID || (member.Status != "working" && member.Status != "input_required") || !validID(member.ParentTurnID) {
		return "", ErrForbidden
	}
	if _, err = s.turn(ctx, tx, in.WorkspaceID, in.ConversationID, member.ParentTurnID); err != nil {
		return "", ErrForbidden
	}
	return member.ParentTurnID, nil
}

func canonicalQuestionSchema(raw json.RawMessage) ([]byte, error) {
	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&value) != nil {
		return nil, ErrInvalid
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		return nil, ErrInvalid
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return nil, ErrInvalid
	}
	return canonical, nil
}

// reusableAnsweredQuestion returns an answer that the same execution already
// consumed and delivered. Object key order in schema JSON is ignored, while
// array order remains significant. Pending or incompletely delivered questions
// are never merged because they still own an independent wait or delivery.
func (s *Store) reusableAnsweredQuestion(ctx context.Context, tx *sql.Tx, in uq.CreateRequest) (uq.Question, error) {
	wantedSchema, err := canonicalQuestionSchema(in.Schema)
	if err != nil {
		return uq.Question{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT document FROM user_questions WHERE workspace=? AND conversation=? AND turn=? AND state=? AND wait_state=? ORDER BY created_at DESC`, in.WorkspaceID, in.ConversationID, in.TurnID, uq.StateAnswered, uq.WaitReturned)
	if err != nil {
		return uq.Question{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		var q uq.Question
		if rows.Scan(&raw) != nil || json.Unmarshal(raw, &q) != nil {
			return uq.Question{}, ErrInvalid
		}
		if q.UserID != s.owner || q.WorkspaceID != in.WorkspaceID || q.ConversationID != in.ConversationID || q.TurnID != in.TurnID || q.MemberID != in.MemberID || q.DeliveryState != uq.DeliveryAccepted || q.Message != strings.TrimSpace(in.Message) {
			continue
		}
		schema, err := canonicalQuestionSchema(q.Schema)
		if err != nil {
			return uq.Question{}, err
		}
		if string(schema) == string(wantedSchema) {
			return q, nil
		}
	}
	if err = rows.Err(); err != nil {
		return uq.Question{}, err
	}
	return uq.Question{}, ErrNotFound
}

func (s *Store) CreateQuestion(ctx context.Context, in uq.CreateRequest) (uq.Question, error) {
	if uq.ValidateCreate(in) != nil || !validID(in.QuestionID) || !validID(in.IdempotencyKey) || !validID(in.WaitOwnerInstance) || (in.MemberID != "" && !validID(in.MemberID)) {
		return uq.Question{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return uq.Question{}, err
	}
	defer tx.Rollback()
	if _, err = s.conversation(ctx, tx, in.WorkspaceID, in.ConversationID); err != nil {
		return uq.Question{}, err
	}
	// ExpiresAt is retained in the compatibility contract but is not part of
	// question identity or lifecycle. A question remains pending until the user
	// explicitly answers, declines, or cancels it.
	d := digest(struct {
		QuestionID, SourceCallID, WorkspaceID, ConversationID, TurnID, MemberID, Message string
		Schema                                                                           json.RawMessage
	}{in.QuestionID, in.SourceCallID, in.WorkspaceID, in.ConversationID, in.TurnID, in.MemberID, in.Message, in.Schema})
	var savedDigest string
	var saved []byte
	err = tx.QueryRowContext(ctx, `SELECT digest,response FROM user_question_commands WHERE workspace=? AND key=?`, in.WorkspaceID, in.IdempotencyKey).Scan(&savedDigest, &saved)
	if err == nil {
		if savedDigest != d {
			return uq.Question{}, ErrConflict
		}
		var out uq.Question
		if json.Unmarshal(saved, &out) != nil {
			return out, ErrInvalid
		}
		return s.question(ctx, tx, in.WorkspaceID, in.ConversationID, out.ID)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return uq.Question{}, err
	}
	parent, err := s.resolveQuestionParent(ctx, tx, in)
	if err != nil {
		return uq.Question{}, err
	}
	if reused, reuseErr := s.reusableAnsweredQuestion(ctx, tx, in); reuseErr == nil {
		if _, err = tx.ExecContext(ctx, `INSERT INTO user_question_commands(workspace,key,digest,question,response) VALUES(?,?,?,?,?)`, in.WorkspaceID, in.IdempotencyKey, d, reused.ID, encode(reused)); err != nil {
			return uq.Question{}, err
		}
		return reused, tx.Commit()
	} else if !errors.Is(reuseErr, ErrNotFound) {
		return uq.Question{}, reuseErr
	}
	now := time.Now().UTC()
	out := uq.Question{ID: in.QuestionID, UserID: s.owner, WorkspaceID: in.WorkspaceID, ConversationID: in.ConversationID, TurnID: in.TurnID, ParentTurnID: parent, MemberID: in.MemberID, Message: strings.TrimSpace(in.Message), Schema: append(json.RawMessage(nil), in.Schema...), State: uq.StatePending, WaitState: uq.WaitWaiting, DeliveryState: uq.DeliveryPending, Revision: 1, CreatedAt: now, WaitOwnerInstance: in.WaitOwnerInstance, WaitHeartbeatAt: &now}
	_, err = tx.ExecContext(ctx, `INSERT INTO user_questions(id,conversation,turn,workspace,state,wait_state,expires_at,created_at,document) VALUES(?,?,?,?,?,?,?,?,?)`, out.ID, out.ConversationID, out.TurnID, out.WorkspaceID, out.State, out.WaitState, 0, out.CreatedAt.UnixNano(), encode(out))
	if err != nil {
		return uq.Question{}, ErrConflict
	}
	if err = s.questionEvent(ctx, tx, out); err != nil {
		return uq.Question{}, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO user_question_commands(workspace,key,digest,question,response) VALUES(?,?,?,?,?)`, in.WorkspaceID, in.IdempotencyKey, d, out.ID, encode(out)); err != nil {
		return uq.Question{}, err
	}
	return out, tx.Commit()
}

func (s *Store) restoreTimedOutQuestionTx(ctx context.Context, tx *sql.Tx, q uq.Question) (uq.Question, error) {
	if q.State != uq.StateTimedOut {
		return q, nil
	}
	// A legacy timeout may already have returned through an old waiter. Do not
	// replay that waiter: reopen only the durable question and require a future
	// Turn to deliver the user's explicit response.
	q.State = uq.StatePending
	q.WaitState = uq.WaitInterrupted
	q.WaitReason = "legacy_question_timeout_removed"
	q.WaitOwnerInstance = ""
	q.WaitHeartbeatAt = nil
	q.DeliveryState = uq.DeliveryPending
	q.DeliveryTurnID = ""
	q.Answers = nil
	q.ExpiresAt = time.Time{}
	q.AnsweredAt = nil
	q.DeliveredAt = nil
	q.Revision++
	if _, err := tx.ExecContext(ctx, `UPDATE user_questions SET state=?,wait_state=?,expires_at=0,document=? WHERE id=? AND state=?`, q.State, q.WaitState, encode(q), q.ID, uq.StateTimedOut); err != nil {
		return q, err
	}
	return q, s.questionEvent(ctx, tx, q)
}

func (s *Store) GetQuestion(ctx context.Context, ws, conv, id string) (uq.Question, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return uq.Question{}, err
	}
	defer tx.Rollback()
	q, err := s.question(ctx, tx, ws, conv, id)
	if err != nil {
		return q, err
	}
	q, err = s.restoreTimedOutQuestionTx(ctx, tx, q)
	if err != nil {
		return q, err
	}
	return q, tx.Commit()
}

func (s *Store) ListQuestions(ctx context.Context, ws, conv string) ([]uq.Question, error) {
	if _, err := s.conversation(ctx, s.db, ws, conv); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM user_questions WHERE workspace=? AND conversation=? ORDER BY created_at`, ws, conv)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	out := make([]uq.Question, 0, len(ids))
	for _, id := range ids {
		q, e := s.GetQuestion(ctx, ws, conv, id)
		if e != nil {
			return nil, e
		}
		out = append(out, q)
	}
	return out, nil
}

func (s *Store) RespondQuestion(ctx context.Context, ws, conv string, in uq.RespondRequest) (uq.Question, error) {
	if uq.ValidateRespond(in) != nil || !validID(in.IdempotencyKey) {
		return uq.Question{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return uq.Question{}, err
	}
	defer tx.Rollback()
	d := digest(in)
	var sd string
	var raw []byte
	err = tx.QueryRowContext(ctx, `SELECT digest,response FROM user_question_commands WHERE workspace=? AND key=?`, ws, in.IdempotencyKey).Scan(&sd, &raw)
	if err == nil {
		if sd != d {
			return uq.Question{}, ErrConflict
		}
		var q uq.Question
		if json.Unmarshal(raw, &q) != nil {
			return q, ErrInvalid
		}
		return s.question(ctx, tx, ws, conv, q.ID)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return uq.Question{}, err
	}
	q, err := s.question(ctx, tx, ws, conv, in.QuestionID)
	if err != nil {
		return q, err
	}
	q, err = s.restoreTimedOutQuestionTx(ctx, tx, q)
	if err != nil {
		return q, err
	}
	if q.State != uq.StatePending || q.Revision != in.ExpectedRevision {
		return q, ErrConflict
	}
	if in.Action == uq.ActionAccept && uq.ValidateAnswers(q.Schema, in.Answers) != nil {
		return q, ErrInvalid
	}
	now := time.Now().UTC()
	q.AnsweredAt = &now
	q.Revision++
	switch in.Action {
	case uq.ActionAccept:
		q.State = uq.StateAnswered
		q.Answers = append(json.RawMessage(nil), in.Answers...)
	case uq.ActionDecline:
		q.State = uq.StateDeclined
	case uq.ActionCancel:
		q.State = uq.StateCancelled
	}
	if _, err = tx.ExecContext(ctx, `UPDATE user_questions SET state=?,document=? WHERE id=?`, q.State, encode(q), q.ID); err != nil {
		return q, err
	}
	if err = s.questionEvent(ctx, tx, q); err != nil {
		return q, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO user_question_commands(workspace,key,digest,question,response) VALUES(?,?,?,?,?)`, ws, in.IdempotencyKey, d, q.ID, encode(q)); err != nil {
		return q, err
	}
	return q, tx.Commit()
}

func (s *Store) MarkQuestionReturned(ctx context.Context, ws, conv string, in uq.ReturnRequest) (uq.Question, error) {
	if !validID(in.QuestionID) || !validID(in.WaitOwnerInstance) {
		return uq.Question{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return uq.Question{}, err
	}
	defer tx.Rollback()
	q, err := s.question(ctx, tx, ws, conv, in.QuestionID)
	if err != nil {
		return q, err
	}
	if q.WaitOwnerInstance != in.WaitOwnerInstance {
		return q, ErrForbidden
	}
	if q.WaitState == uq.WaitReturned {
		return q, nil
	}
	if q.WaitState != uq.WaitWaiting || q.State == uq.StatePending {
		return q, ErrConflict
	}
	now := time.Now().UTC()
	q.WaitState = uq.WaitReturned
	q.WaitReason = ""
	q.DeliveryState = uq.DeliveryAccepted
	q.DeliveredAt = &now
	q.Revision++
	if _, err = tx.ExecContext(ctx, `UPDATE user_questions SET wait_state=?,document=? WHERE id=?`, q.WaitState, encode(q), q.ID); err != nil {
		return q, err
	}
	if err = s.questionEvent(ctx, tx, q); err != nil {
		return q, err
	}
	return q, tx.Commit()
}

func (s *Store) InterruptQuestion(ctx context.Context, ws, conv string, in uq.InterruptRequest) (uq.Question, error) {
	if !validID(in.QuestionID) || strings.TrimSpace(in.Reason) == "" || len(in.Reason) > 500 {
		return uq.Question{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return uq.Question{}, err
	}
	defer tx.Rollback()
	q, err := s.question(ctx, tx, ws, conv, in.QuestionID)
	if err != nil {
		return q, err
	}
	if q.WaitState == uq.WaitInterrupted {
		return q, nil
	}
	if in.WaitOwnerInstance != "" && q.WaitOwnerInstance != in.WaitOwnerInstance {
		return q, ErrForbidden
	}
	if q.WaitState != uq.WaitWaiting {
		return q, ErrConflict
	}
	q.WaitState = uq.WaitInterrupted
	q.WaitReason = strings.TrimSpace(in.Reason)
	q.WaitOwnerInstance = ""
	q.WaitHeartbeatAt = nil
	q.Revision++
	if _, err = tx.ExecContext(ctx, `UPDATE user_questions SET wait_state=?,document=? WHERE id=?`, q.WaitState, encode(q), q.ID); err != nil {
		return q, err
	}
	if err = s.questionEvent(ctx, tx, q); err != nil {
		return q, err
	}
	return q, tx.Commit()
}

func (s *Store) HeartbeatQuestion(ctx context.Context, ws, conv string, in uq.HeartbeatRequest) (uq.Question, error) {
	if !validID(in.QuestionID) || !validID(in.WaitOwnerInstance) {
		return uq.Question{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return uq.Question{}, err
	}
	defer tx.Rollback()
	q, err := s.question(ctx, tx, ws, conv, in.QuestionID)
	if err != nil {
		return q, err
	}
	if q.WaitState != uq.WaitWaiting || q.WaitOwnerInstance != in.WaitOwnerInstance {
		return q, ErrConflict
	}
	now := time.Now().UTC()
	q.WaitHeartbeatAt = &now
	if _, err = tx.ExecContext(ctx, `UPDATE user_questions SET document=? WHERE id=?`, encode(q), q.ID); err != nil {
		return q, err
	}
	return q, tx.Commit()
}

func (s *Store) DeliverQuestion(ctx context.Context, ws, conv string, in uq.DeliverRequest) (uq.Question, error) {
	if uq.ValidateDeliver(in) != nil || !validID(in.IdempotencyKey) || !validID(in.DeliveryTurnID) {
		return uq.Question{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return uq.Question{}, err
	}
	defer tx.Rollback()
	d := digest(in)
	var sd string
	var raw []byte
	err = tx.QueryRowContext(ctx, `SELECT digest,response FROM user_question_commands WHERE workspace=? AND key=?`, ws, in.IdempotencyKey).Scan(&sd, &raw)
	if err == nil {
		if sd != d {
			return uq.Question{}, ErrConflict
		}
		var q uq.Question
		if json.Unmarshal(raw, &q) != nil {
			return q, ErrInvalid
		}
		return s.question(ctx, tx, ws, conv, q.ID)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return uq.Question{}, err
	}
	q, err := s.question(ctx, tx, ws, conv, in.QuestionID)
	if err != nil {
		return q, err
	}
	if q.WaitState != uq.WaitInterrupted || q.State == uq.StatePending || q.Revision != in.ExpectedRevision {
		return q, ErrConflict
	}
	if _, err = s.turn(ctx, tx, ws, conv, in.DeliveryTurnID); err != nil {
		return q, err
	}
	now := time.Now().UTC()
	q.DeliveryState = in.State
	q.DeliveryTurnID = in.DeliveryTurnID
	q.DeliveredAt = &now
	q.Revision++
	if _, err = tx.ExecContext(ctx, `UPDATE user_questions SET document=? WHERE id=?`, encode(q), q.ID); err != nil {
		return q, err
	}
	if err = s.questionEvent(ctx, tx, q); err != nil {
		return q, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO user_question_commands(workspace,key,digest,question,response) VALUES(?,?,?,?,?)`, ws, in.IdempotencyKey, d, q.ID, encode(q)); err != nil {
		return q, err
	}
	return q, tx.Commit()
}

func (s *Store) InterruptQuestionWaits(ctx context.Context, tx *sql.Tx, ws, conv, turn, reason string) error {
	rows, err := tx.QueryContext(ctx, `SELECT document FROM user_questions WHERE workspace=? AND conversation=? AND (turn=? OR json_extract(document,'$.parentTurnId')=?) AND wait_state=?`, ws, conv, turn, turn, uq.WaitWaiting)
	if err != nil {
		return err
	}
	var questions []uq.Question
	for rows.Next() {
		var raw []byte
		var q uq.Question
		if rows.Scan(&raw) != nil || json.Unmarshal(raw, &q) != nil {
			rows.Close()
			return ErrInvalid
		}
		questions = append(questions, q)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, q := range questions {
		q.WaitState = uq.WaitInterrupted
		q.WaitReason = reason
		q.WaitOwnerInstance = ""
		q.WaitHeartbeatAt = nil
		q.Revision++
		if _, err = tx.ExecContext(ctx, `UPDATE user_questions SET wait_state=?,document=? WHERE id=?`, q.WaitState, encode(q), q.ID); err != nil {
			return err
		}
		if err = s.questionEvent(ctx, tx, q); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ExpireQuestionWaitLeases(ctx context.Context, before time.Time) error {
	rows, err := s.db.QueryContext(ctx, `SELECT workspace,conversation,id FROM user_questions WHERE wait_state=? AND COALESCE(json_extract(document,'$.waitHeartbeatAt'),'')<>'' AND json_extract(document,'$.waitHeartbeatAt')<?`, uq.WaitWaiting, before.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	var ids [][3]string
	for rows.Next() {
		var v [3]string
		if rows.Scan(&v[0], &v[1], &v[2]) != nil {
			rows.Close()
			return ErrInvalid
		}
		ids = append(ids, v)
	}
	rows.Close()
	for _, v := range ids {
		_, e := s.InterruptQuestion(ctx, v[0], v[1], uq.InterruptRequest{QuestionID: v[2], Reason: "wait_lease_expired"})
		if e != nil && !errors.Is(e, ErrConflict) {
			return e
		}
	}
	return nil
}
