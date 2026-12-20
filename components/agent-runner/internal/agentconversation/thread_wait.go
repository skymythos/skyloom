package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"time"
)

// applyThreadWait 优先使用持久问题；native等待只由明确恢复事件解除，忽略token和心跳。
func applyThreadWait(ctx context.Context, q queryer, th api.Thread, o *api.ThreadOverview) error {
	waiting, at, err := structuredThreadWait(ctx, q, th)
	if err != nil {
		return err
	}
	if !waiting {
		waiting, at, err = nativeThreadWait(ctx, q, th)
		if err != nil {
			return err
		}
	}
	var memberWaiting int
	err = q.QueryRowContext(ctx, `SELECT count(*) FROM collaboration WHERE conversation=? AND kind='member' AND json_extract(document,'$.status')='input_required'`, th.ID).Scan(&memberWaiting)
	if err != nil {
		return err
	}
	if waiting || memberWaiting > 0 {
		o.ExecutionState, o.BoardColumn = "waiting_input", "blocked"
		o.Blocker = &api.ThreadBlocker{Code: "input_required", Reason: "等待问题回答", Owner: "user", NextAction: "回答待处理问题", WaitingSince: at}
		return nil
	}
	var active int
	err = q.QueryRowContext(ctx, `SELECT count(*) FROM collaboration WHERE conversation=? AND kind='member' AND json_extract(document,'$.status')='working'`, th.ID).Scan(&active)
	if err != nil {
		return err
	}
	if active > 0 && o.BoardColumn != "progress" {
		o.ExecutionState, o.BoardColumn = "running", "progress"
	}
	return nil
}
func structuredThreadWait(ctx context.Context, q queryer, th api.Thread) (bool, *time.Time, error) {
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT uq.document FROM user_questions uq JOIN turns t ON t.id=uq.turn WHERE uq.conversation=? AND uq.state='pending' AND COALESCE(json_extract(t.document,'$.executionGeneration'),0)=? ORDER BY uq.created_at LIMIT 1`, th.ID, th.ExecutionGeneration).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	var question struct {
		CreatedAt time.Time `json:"createdAt"`
	}
	if json.Unmarshal(raw, &question) != nil {
		return false, nil, ErrInvalid
	}
	if question.CreatedAt.IsZero() {
		return true, nil, nil
	}
	return true, &question.CreatedAt, nil
}
func nativeThreadWait(ctx context.Context, q queryer, th api.Thread) (bool, *time.Time, error) {
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT e.document FROM turns t JOIN events e ON e.turn=t.id WHERE t.conversation=? AND t.status='running' AND COALESCE(json_extract(t.document,'$.executionGeneration'),0)=? AND e.sequence=(SELECT ee.sequence FROM events ee WHERE ee.turn=t.id AND ((json_extract(ee.document,'$.type')='agent.acp' AND json_extract(ee.document,'$.data.kind') IN ('input_required','question','tool','permission_resolved','completed','failed')) OR (json_extract(ee.document,'$.type')='question.updated' AND json_extract(ee.document,'$.data.state') IN ('answered','declined','cancelled'))) ORDER BY ee.sequence DESC LIMIT 1) AND json_extract(e.document,'$.type')='agent.acp' AND json_extract(e.document,'$.data.kind') IN ('input_required','question') ORDER BY e.cursor LIMIT 1`, th.ID, th.ExecutionGeneration).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	var event api.Event
	if json.Unmarshal(raw, &event) != nil {
		return false, nil, ErrInvalid
	}
	if event.OccurredAt.IsZero() {
		return true, nil, nil
	}
	return true, &event.OccurredAt, nil
}
