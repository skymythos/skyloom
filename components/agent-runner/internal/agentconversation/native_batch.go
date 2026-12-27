package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation/threadwait"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// AppendNativeBatch 原子提交一批有序原生事件及终态；重复帧须内容相同，间隙使整批回滚。
func (s *Store) AppendNativeBatch(ctx context.Context, ws, conv, id string, events []native.Event) error {
	return s.appendNativeBatch(ctx, ws, conv, id, "", events, nil)
}

func (s *Store) appendNativeBatch(ctx context.Context, ws, conv, id, member string, events []native.Event, mcp []native.MCPToolIdentity) error {
	if err := validateNativeBatch(events); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	t, err := s.turn(ctx, tx, ws, conv, id)
	if err != nil {
		return err
	}
	if err = s.validateNativeMember(ctx, tx, conv, t.MessageID, member); err != nil {
		return err
	}
	if err = s.applyNativeBatch(ctx, tx, conv, &t, events, mcp); err != nil {
		return err
	}
	return tx.Commit()
}

func validateNativeBatch(events []native.Event) error {
	if len(events) == 0 || len(events) > 256 {
		return ErrInvalid
	}
	for _, event := range events {
		if event.Sequence == 0 || len(encode(event)) > 256<<10 {
			return ErrInvalid
		}
	}
	return nil
}

func (s *Store) applyNativeBatch(ctx context.Context, tx *sql.Tx, conv string, t *api.Turn, events []native.Event, mcp []native.MCPToolIdentity) error {
	last, err := lastNativeSequence(ctx, tx, conv, t.ID)
	if err != nil {
		return err
	}
	projection, err := nativeProjection(ctx, tx, conv, t.ID, last)
	if err != nil {
		return err
	}
	// 每批复用 INSERT，避免每帧重新编译日志捕获触发器；仍由同一事务原子提交。
	insert, err := tx.PrepareContext(ctx, `INSERT INTO events(conversation,turn,sequence,document) VALUES(?,?,?,?)`)
	if err != nil {
		return err
	}
	defer func() { _ = insert.Close() }()
	changed, err := s.appendNativeProjectionFrames(ctx, tx, insert, conv, t, events, mcp, &projection)
	if err != nil || !changed {
		return err
	}
	if err = liveNativeMessage(ctx, tx, conv, t, projection.snapshot()); err != nil {
		return err
	}
	if err = saveNativeProjection(ctx, tx, t.ID, &projection); err != nil {
		return err
	}
	return saveNativeProgress(ctx, tx, conv, *t)
}

func (s *Store) appendNativeProjectionFrames(ctx context.Context, tx *sql.Tx, insert *sql.Stmt, conv string, t *api.Turn, events []native.Event, mcp []native.MCPToolIdentity, projection *nativeSegmentProjection) (bool, error) {
	changed := false
	for _, event := range events {
		if event.Sequence <= projection.segment.sequence {
			if err := checkNativeDuplicate(ctx, tx, t.ID, event); err != nil {
				return false, err
			}
			continue
		}
		if event.Sequence != projection.segment.sequence+1 || !nativeTurnAcceptsEvent(*t, event) {
			return false, ErrConflict
		}
		if err := s.appendNativeFrame(ctx, tx, insert, conv, t, event, mcp, projection); err != nil {
			return false, err
		}
		projection.append(event)
		changed = true
	}
	return changed, nil
}

// 运行中取消只发出停止请求；执行退出前仍须排空已接收通知。
// 这些帧只记录历史，不能把 canceled 改成 succeeded/failed 或再发协作完成回执。
func nativeTurnAcceptsEvent(t api.Turn, event native.Event) bool {
	return t.Status == "running" || event.Kind == "input" || (t.Status == "canceled" && !t.ExecutionStopped)
}

func (s *Store) validateNativeMember(ctx context.Context, tx *sql.Tx, conv, message, member string) error {
	if member == "" {
		return nil
	}
	var raw []byte
	if err := tx.QueryRowContext(ctx, `SELECT document FROM messages WHERE id=? AND conversation=?`, message, conv).Scan(&raw); err != nil {
		return err
	}
	var source api.Message
	if json.Unmarshal(raw, &source) != nil {
		return ErrInvalid
	}
	if source.Action != "role_agent_dispatch" || source.Recipient == nil || source.Recipient.SessionID != member {
		return ErrForbidden
	}
	return nil
}

const lastNativeSequenceSQL = `SELECT json_extract(document,'$.data.sequence') FROM events WHERE turn=? AND json_valid(document) AND json_extract(document,'$.type')='agent.acp' ORDER BY json_extract(document,'$.data.sequence') DESC LIMIT 1`

func lastNativeSequence(ctx context.Context, tx *sql.Tx, conv, id string) (uint64, error) {
	if err := checkEventDocuments(ctx, tx, conv, id); err != nil {
		return 0, err
	}
	var last uint64
	err := tx.QueryRowContext(ctx, lastNativeSequenceSQL, id).Scan(&last)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return last, err
}

func checkNativeDuplicate(ctx context.Context, tx *sql.Tx, id string, event native.Event) error {
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT json_extract(document,'$.data') FROM events WHERE turn=? AND json_valid(document) AND json_extract(document,'$.type')='agent.acp' AND json_extract(document,'$.data.sequence')=?`, id, event.Sequence).Scan(&raw)
	if err != nil {
		return ErrConflict
	}
	var prior native.Event
	if json.Unmarshal(raw, &prior) != nil || digest(prior) != digest(event) {
		return ErrConflict
	}
	return nil
}

func (s *Store) appendNativeFrame(ctx context.Context, tx *sql.Tx, insert *sql.Stmt, conv string, t *api.Turn, event native.Event, mcp []native.MCPToolIdentity, projection *nativeSegmentProjection) error {
	now := time.Now().UTC()
	e := api.Event{TurnID: t.ID, Sequence: t.NextEventSequence, Type: "agent.acp", Data: encode(event), OccurredAt: now}
	t.NextEventSequence++
	if _, err := insert.ExecContext(ctx, conv, e.TurnID, e.Sequence, encode(e)); err != nil {
		return err
	}
	if t.Status != "canceled" || event.Kind == "input" {
		if err := s.applyNativeFrame(ctx, tx, conv, t, event, now, projection); err != nil {
			return err
		}
	}
	t.Revision++
	t.UpdatedAt = now
	return appendMemberMCPUsage(ctx, tx, conv, t, event, mcp, now)
}

func (s *Store) applyNativeFrame(ctx context.Context, tx *sql.Tx, conv string, t *api.Turn, event native.Event, now time.Time, projection *nativeSegmentProjection) error {
	if event.Kind == "permission" && event.Permission != nil {
		if err := s.recordPermissionRequest(ctx, tx, conv, t.WorkspaceID, t.ID, *event.Permission, now); err != nil {
			return err
		}
	} else if event.Kind == "permission_resolved" && event.Permission != nil {
		if err := s.markPermissionReturned(ctx, tx, event.Permission.ID, "", now); err != nil {
			return err
		}
	}
	if err := s.applyThreadPassNativeFrame(ctx, tx, conv, *t, event, now); err != nil {
		return err
	}
	if err := applyMainInputNative(ctx, tx, conv, t, event, projection); err != nil {
		return err
	}
	receiptText := event.Text
	if event.Kind == "completed" && strings.TrimSpace(receiptText) == "" {
		receiptText = projection.snapshot().text
	}
	if event.Kind == "yielded" {
		if err := s.appendNativeYielded(ctx, tx, conv, t, event, now, projection.snapshot()); err != nil {
			return err
		}
		return nil
	}
	if event.Kind == "completed" || event.Kind == "failed" {
		if err := s.appendNativeTerminal(ctx, tx, conv, t, event, now, projection.snapshot()); err != nil {
			return err
		}
	}
	return s.recordThreadReceipt(ctx, tx, *t, event.Kind, receiptText, event.Sequence)
}

func saveNativeProgress(ctx context.Context, tx *sql.Tx, conv string, t api.Turn) error {
	if _, err := tx.ExecContext(ctx, `UPDATE turns SET document=?,status=? WHERE id=?`, encode(t), t.Status, t.ID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE conversations SET document=json_set(document,'$.updatedAt',?) WHERE id=?`, t.UpdatedAt.Format(time.RFC3339Nano), conv)
	return err
}

func (s *Store) appendNativeTerminal(ctx context.Context, tx *sql.Tx, conv string, t *api.Turn, event native.Event, now time.Time, segment mainInputSegment) error {
	t.Status = "succeeded"
	kind := "turn.succeeded"
	if event.Kind == "failed" {
		t.Status = "failed"
		kind = "turn.failed"
		t.FailureCode = event.ErrorCode
		if t.FailureCode == "" {
			t.FailureCode = "runtime_failed"
		}
		t.FailureMessage = event.Text
	}
	t.CompletedAt = &now
	if err := s.clearThreadPassResumeTx(ctx, tx, t.ID, now); err != nil {
		return err
	}
	if event.Kind == "completed" {
		if err := appendNativeReply(ctx, tx, conv, t, event, now, segment); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO learning_outbox(turn) VALUES(?) ON CONFLICT DO NOTHING`, t.ID); err != nil {
		return err
	}
	data, err := terminalUsageData(ctx, tx, *t, event)
	if err != nil {
		return err
	}
	e := api.Event{TurnID: t.ID, Sequence: t.NextEventSequence, Type: kind, Data: data, OccurredAt: now}
	t.NextEventSequence++
	if _, err = appendEvent(ctx, tx, conv, e); err != nil {
		return err
	}
	if event.Kind == "completed" && segment.inputID == "" {
		return s.finalizeThreadCoordinationTurn(ctx, tx, conv, t, now)
	}
	return nil
}

func (s *Store) appendNativeYielded(ctx context.Context, tx *sql.Tx, conv string, t *api.Turn, event native.Event, now time.Time, segment mainInputSegment) error {
	if err := threadwait.EnsureWaitForYieldedTx(ctx, tx, *t, event.Data); err != nil {
		return ErrConflict
	}
	t.Status = "yielded"
	t.CompletedAt = &now
	if err := s.clearThreadPassResumeTx(ctx, tx, t.ID, now); err != nil {
		return err
	}
	if strings.TrimSpace(segment.text) != "" || len(segment.content) > 0 {
		segment.sequence = event.Sequence
		if err := writeNativeSegment(ctx, tx, conv, t, segment, now); err != nil {
			return err
		}
	}
	data, err := terminalUsageData(ctx, tx, *t, event)
	if err != nil {
		return err
	}
	e := api.Event{TurnID: t.ID, Sequence: t.NextEventSequence, Type: "turn.yielded", Data: data, OccurredAt: now}
	t.NextEventSequence++
	_, err = appendEvent(ctx, tx, conv, e)
	return err
}

func appendNativeReply(ctx context.Context, tx *sql.Tx, conv string, t *api.Turn, event native.Event, now time.Time, segment mainInputSegment) error {
	if segment.inputID == "" && event.Text != "" {
		segment.text = event.Text
		segment.content = replaceMessageText(segment.content, event.Text)
	}
	if segment.content == nil {
		segment.text = "本轮原生 Agent 已结束，请查看执行记录。"
		segment.content = textContent(segment.text)
	}
	segment.sequence = event.Sequence
	return writeNativeSegment(ctx, tx, conv, t, segment, now)
}

// NativeTurnEvents 返回已提交的原生帧；原生 Manager 从同一日志投影恢复，不另写正文日志。
func (s *Store) NativeTurnEvents(ctx context.Context, ws, conv, id string) ([]native.Event, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = s.turn(ctx, tx, ws, conv, id); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT json_extract(document,'$.data') FROM events WHERE turn=? AND json_extract(document,'$.type')='agent.acp' ORDER BY sequence`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []native.Event{}
	for rows.Next() {
		var raw []byte
		var event native.Event
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if json.Unmarshal(raw, &event) != nil || event.Sequence != uint64(len(out)+1) {
			return nil, ErrConflict
		}
		out = append(out, event)
	}
	return out, rows.Err()
}
