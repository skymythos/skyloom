package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (s *Store) cleanupThread(ctx context.Context, q api.Request) (api.Thread, error) {
	var input api.ThreadCleanup
	if json.Unmarshal(q.Value, &input) != nil || input.ExpectedRevision == 0 {
		return api.Thread{}, ErrInvalid
	}
	if s.threadWorkspace == nil {
		return api.Thread{}, ErrUnavailable
	}
	thread, previous, err := s.admitThreadCleanup(ctx, q, input)
	if err != nil || thread.State == api.ThreadCleaned {
		return thread, err
	}
	result, cleanupErr := s.threadWorkspace.Cleanup(ctx, thread, input.DiscardChanges)
	next := api.ThreadCleaned
	if cleanupErr != nil {
		next = api.ThreadCleaning
	}
	if errors.Is(cleanupErr, ErrConflict) && previous != api.ThreadCleaning {
		next = previous
	}
	thread, err = s.settleThread(context.WithoutCancel(ctx), thread, result, next)
	return thread, errors.Join(cleanupErr, err)
}

func (s *Store) admitThreadCleanup(ctx context.Context, q api.Request, input api.ThreadCleanup) (api.Thread, api.ThreadState, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return api.Thread{}, "", err
	}
	defer func() { _ = tx.Rollback() }()
	thread, err := s.requestedThread(ctx, tx, q)
	if err != nil {
		return thread, "", err
	}
	_, replay, err := projectCommand(ctx, tx, q.WorkspaceID, q.IdempotencyKey, q.Operation, threadFingerprint(q))
	if err != nil {
		return thread, "", err
	}
	if err = cleanupRevision(thread, input.ExpectedRevision, replay); err != nil {
		return thread, "", err
	}
	previous := thread.State
	if previous == api.ThreadCleaned {
		return thread, previous, finishThreadCleanupCommand(ctx, tx, q, thread, replay)
	}
	if previous == api.ThreadPreparing {
		return thread, previous, ErrConflict
	}
	if err = threadIdle(ctx, tx, thread.ID); err != nil {
		return thread, previous, err
	}
	thread.State = api.ThreadCleaning
	thread.Revision++
	thread.UpdatedAt = time.Now().UTC()
	if err = saveThread(ctx, tx, thread); err != nil {
		return thread, previous, err
	}
	if err = saveThreadCleanupCommand(ctx, tx, q, thread, replay); err != nil {
		return thread, previous, err
	}
	return thread, previous, tx.Commit()
}

func finishThreadCleanupCommand(ctx context.Context, tx *sql.Tx, q api.Request, thread api.Thread, replay bool) error {
	if err := saveThreadCleanupCommand(ctx, tx, q, thread, replay); err != nil {
		return err
	}
	return tx.Commit()
}

func cleanupRevision(thread api.Thread, revision uint64, replay bool) error {
	if !replay && thread.Revision != revision {
		return ErrConflict
	}
	return nil
}

func saveThreadCleanupCommand(ctx context.Context, tx *sql.Tx, q api.Request, thread api.Thread, replay bool) error {
	if replay {
		return nil
	}
	return saveProjectCommand(ctx, tx, q, threadFingerprint(q), thread)
}

func threadIdle(ctx context.Context, tx *sql.Tx, id string) error {
	var active int
	err := tx.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM turns WHERE conversation=? AND (status IN ('queued','running') OR (status='canceled' AND COALESCE(json_extract(document,'$.executionStopped'),0)=0))) +
		(SELECT count(*) FROM collaboration WHERE conversation=? AND kind='member' AND json_extract(document,'$.status') IN ('working','input_required'))`, id, id).Scan(&active)
	if err != nil {
		return err
	}
	if active != 0 {
		return ErrActive
	}
	return nil
}

func validThreadReview(input api.ThreadReview) bool {
	return input.ExpectedRevision > 0 && len(input.Note) <= 16000 && (input.Status == api.ThreadReviewAccepted || input.Status == api.ThreadReviewRejected)
}

func reviewableThread(thread api.Thread, revision uint64) bool {
	return thread.Revision == revision && (thread.State == api.ThreadActive || thread.State == api.ThreadCleaned)
}

func (s *Store) reviewThread(ctx context.Context, q api.Request) (api.Thread, error) {
	var input api.ThreadReview
	if json.Unmarshal(q.Value, &input) != nil || !validThreadReview(input) {
		return api.Thread{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return api.Thread{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, replay, err := projectCommand(ctx, tx, q.WorkspaceID, q.IdempotencyKey, q.Operation, threadFingerprint(q)); err != nil {
		return api.Thread{}, err
	} else if replay {
		return s.requestedThread(ctx, tx, q)
	}
	thread, err := s.requestedThread(ctx, tx, q)
	if err != nil {
		return thread, err
	}
	if !reviewableThread(thread, input.ExpectedRevision) {
		return thread, ErrConflict
	}
	if err = threadIdle(ctx, tx, thread.ID); err != nil {
		return thread, err
	}
	if err = validDeliveryReview(ctx, tx, thread, input); err != nil {
		return thread, err
	}
	escalation, err := checkAutonomousReworkLimit(ctx, tx, thread, input)
	if err != nil {
		return thread, err
	}
	if escalation.Triggered {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			return thread, rbErr
		}
		if attentionErr := s.recordReworkEscalationAttention(ctx, thread, input.DeliveryID, escalation.Reason); attentionErr != nil {
			return thread, attentionErr
		}
		return thread, fmt.Errorf("%w: %s", ErrConflict, escalation.Reason)
	}
	if err = recordDeliveryReview(ctx, tx, thread, input); err != nil {
		return thread, err
	}
	reviewChanged := thread.ReviewStatus != input.Status
	thread.ReviewStatus, thread.ReviewNote = input.Status, strings.TrimSpace(input.Note)
	thread.Revision++
	thread.UpdatedAt = time.Now().UTC()
	if reviewChanged {
		if err = s.projectThreadReview(ctx, tx, thread); err != nil {
			return thread, err
		}
	}
	if err = finishThreadReview(ctx, tx, q, thread); err != nil {
		return thread, err
	}
	return s.Thread(ctx, thread.WorkspaceID, thread.ID)
}

func finishThreadReview(ctx context.Context, tx *sql.Tx, q api.Request, thread api.Thread) error {
	if err := saveThread(ctx, tx, thread); err != nil {
		return err
	}
	if err := saveProjectCommand(ctx, tx, q, threadFingerprint(q), thread); err != nil {
		return err
	}
	return tx.Commit()
}

const maxAutonomousThreadReworks = 3

type reworkEscalation struct {
	Triggered bool
	Reason    string
}

func reworkEscalationMessageID(threadID, deliveryID string) string {
	return "thread-rework-escalated-" + digest([]string{threadID, deliveryID})
}

func checkAutonomousReworkLimit(ctx context.Context, tx *sql.Tx, th api.Thread, in api.ThreadReview) (reworkEscalation, error) {
	if in.Status != api.ThreadReviewRejected || in.Source != "agent_tool" {
		return reworkEscalation{}, nil
	}
	priorRejects, err := consecutiveAutonomousRejects(ctx, tx, th.ID)
	if err != nil {
		return reworkEscalation{}, err
	}
	if priorRejects >= maxAutonomousThreadReworks {
		return reworkEscalation{
			Triggered: true,
			Reason:    fmt.Sprintf("已连续自主退回返工 %d 次，达到上限（%d 次），需要人工审阅并决定下一步。", priorRejects, maxAutonomousThreadReworks),
		}, nil
	}
	if priorRejects >= 1 && len(th.Repositories) > 0 {
		noDiff, err := consecutiveNoDiffDelivery(ctx, tx, th, in.DeliveryID)
		if err != nil {
			return reworkEscalation{}, err
		}
		if noDiff {
			return reworkEscalation{
				Triggered: true,
				Reason:    "连续两代交付的代码差异（diff/HEAD/content）无实质变化，已熔断自主返工，请人工检查并介入。",
			}, nil
		}
	}
	return reworkEscalation{}, nil
}

func consecutiveAutonomousRejects(ctx context.Context, q queryer, threadID string) (_ int, err error) {
	rows, err := q.QueryContext(ctx, `SELECT document FROM project_thread_reviews WHERE thread=? ORDER BY rowid DESC`, threadID)
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	count := 0
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return 0, err
		}
		var r api.ThreadReview
		if json.Unmarshal(raw, &r) != nil {
			return 0, ErrInvalid
		}
		if r.Status == api.ThreadReviewAccepted || r.Source != "agent_tool" {
			break
		}
		if r.Status == api.ThreadReviewRejected {
			count++
		}
	}
	return count, rows.Err()
}

func (s *Store) recordReworkEscalationAttention(ctx context.Context, th api.Thread, deliveryID, reason string) (err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			err = errors.Join(err, rbErr)
		}
	}()
	msg := api.Message{
		ID:     reworkEscalationMessageID(th.ID, deliveryID),
		Action: projectThreadAttentionRequiredAction,
		Text:   reason,
	}
	if err = s.appendProjectThreadAttention(ctx, tx, th, msg, "rework_limit_reached"); err != nil {
		return err
	}
	return tx.Commit()
}

func reworkEscalationRecorded(ctx context.Context, q queryer, th api.Thread, d api.DeliveryRevision) (string, bool, error) {
	if th.ParentConversationID == "" {
		return "", false, nil
	}
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT document FROM messages WHERE id=? AND conversation=?`, reworkEscalationMessageID(th.ID, d.ID), th.ParentConversationID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	var msg api.Message
	if json.Unmarshal(raw, &msg) != nil {
		return "", false, ErrInvalid
	}
	return msg.Text, true, nil
}
