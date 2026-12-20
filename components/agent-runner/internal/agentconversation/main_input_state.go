package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func readMainInput(ctx context.Context, tx *sql.Tx, conv, id string) (api.MainInputReceipt, error) {
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT document FROM main_inputs WHERE id=? AND conversation=?`, id, conv).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return api.MainInputReceipt{}, ErrNotFound
	}
	var receipt api.MainInputReceipt
	if err == nil {
		err = json.Unmarshal(raw, &receipt)
	}
	return receipt, err
}

func (s *Store) mainInput(ctx context.Context, ws, conv, id string) (api.MainInputReceipt, api.Message, api.Turn, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return api.MainInputReceipt{}, api.Message{}, api.Turn{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = s.conversation(ctx, tx, ws, conv); err != nil {
		return api.MainInputReceipt{}, api.Message{}, api.Turn{}, err
	}
	r, err := readMainInput(ctx, tx, conv, id)
	if err != nil {
		return r, api.Message{}, api.Turn{}, err
	}
	t, err := s.turn(ctx, tx, ws, conv, r.TurnID)
	var raw []byte
	if err == nil {
		err = tx.QueryRowContext(ctx, `SELECT document FROM messages WHERE id=? AND conversation=?`, r.MessageID, conv).Scan(&raw)
	}
	var m api.Message
	if err == nil {
		err = json.Unmarshal(raw, &m)
	}
	return r, m, t, err
}

// updateMainInput 的投递意图先于 RPC 持久化为 unknown；只有证明未调用原生引擎
// 才允许恢复 received。delivered 是上下文消费证据，优先于取消/超时的较弱回执。
func (s *Store) updateMainInput(ctx context.Context, ws, conv, id, state, failure string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = s.conversation(ctx, tx, ws, conv); err != nil {
		return err
	}
	r, err := readMainInput(ctx, tx, conv, id)
	if err != nil {
		return err
	}
	t, err := s.turn(ctx, tx, ws, conv, r.TurnID)
	if err != nil {
		return err
	}
	changed, err := writeMainInputState(ctx, tx, conv, r, state, failure)
	if err != nil || !changed {
		return err
	}
	e := api.Event{TurnID: t.ID, Sequence: t.NextEventSequence, Type: "main.input.updated", Data: encode(map[string]string{"inputId": id, "state": state}), OccurredAt: time.Now().UTC()}
	if _, err = appendEvent(ctx, tx, conv, e); err != nil {
		return err
	}
	t.NextEventSequence++
	t.Revision++
	if _, err = tx.ExecContext(ctx, `UPDATE turns SET document=? WHERE id=?`, encode(t), t.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func writeMainInputState(ctx context.Context, tx *sql.Tx, conv string, r api.MainInputReceipt, state, failure string) (bool, error) {
	if mainInputStateUnchanged(r.State, state) {
		return false, nil
	}
	switch state {
	case api.MainInputReceived, api.MainInputAccepted, api.MainInputDelivered, api.MainInputUnknown, api.MainInputCancelled, api.MainInputFailed:
	default:
		return false, ErrInvalid
	}
	r.State, r.FailureCode, r.UpdatedAt = state, failure, time.Now().UTC()
	var raw []byte
	var existingOrdinal int64
	if err := tx.QueryRowContext(ctx, `SELECT ordinal,document FROM messages WHERE id=? AND conversation=?`, r.MessageID, conv).Scan(&existingOrdinal, &raw); err != nil {
		return false, err
	}
	var m api.Message
	if err := json.Unmarshal(raw, &m); err != nil {
		return false, err
	}
	m.Ordinal = existingOrdinal
	m.MainInput = &r
	if state == api.MainInputDelivered {
		m.DeliveredAt = &r.UpdatedAt
	}
	if _, err := tx.ExecContext(ctx, `UPDATE main_inputs SET document=? WHERE id=? AND conversation=?`, encode(r), r.ID, conv); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE messages SET document=? WHERE id=? AND conversation=?`, encode(m), m.ID, conv); err != nil {
		return false, err
	}
	_, err := tx.ExecContext(ctx, `UPDATE requests SET response=json_set(response,'$.mainInput',json(?),'$.message',json(?)) WHERE conversation=? AND json_extract(response,'$.mainInput.id')=?`, string(encode(r)), string(encode(m)), conv, r.ID)
	return err == nil, err
}

func applyMainInputNative(ctx context.Context, tx *sql.Tx, conv string, turn *api.Turn, event native.Event, projection *nativeSegmentProjection) error {
	if event.Kind != "input" {
		return nil
	}
	r, err := readMainInput(ctx, tx, conv, event.InputID)
	if err != nil {
		return err
	}
	if r.TurnID != turn.ID {
		return ErrForbidden
	}
	switch event.InputState {
	case api.MainInputAccepted, api.MainInputDelivered, api.MainInputUnknown, api.MainInputCancelled:
		if event.InputState == api.MainInputDelivered {
			if err = verifyMainInputConsumptionOrder(ctx, tx, conv, r); err != nil {
				return err
			}
			if err = saveMainInputBoundary(ctx, tx, conv, turn, event, projection.snapshot()); err != nil {
				return err
			}
		}
		_, err = writeMainInputState(ctx, tx, conv, r, event.InputState, "")
		return err
	default:
		return ErrInvalid
	}
}

func verifyMainInputConsumptionOrder(ctx context.Context, tx *sql.Tx, conv string, r api.MainInputReceipt) error {
	if r.State == api.MainInputDelivered {
		return nil
	}
	var earlier int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM main_inputs i JOIN messages m ON m.id=json_extract(i.document,'$.messageId') WHERE i.conversation=? AND i.turn=? AND m.ordinal<(SELECT ordinal FROM messages WHERE id=?) AND json_extract(i.document,'$.state') NOT IN ('delivered','cancelled','failed')`, conv, r.TurnID, r.MessageID).Scan(&earlier)
	if err != nil {
		return err
	}
	if earlier > 0 {
		return ErrConflict
	}
	return nil
}

type recoverableMainInput struct {
	conv    string
	receipt api.MainInputReceipt
}

func (s *Store) recoverMainInputs(ctx context.Context) error {
	inputs, err := s.readRecoverableMainInputs(ctx)
	if err != nil {
		return err
	}
	for _, p := range inputs {
		state := api.MainInputUnknown
		if p.receipt.State == api.MainInputReceived {
			state = api.MainInputFailed
		}
		var ws string
		if err = s.db.QueryRowContext(ctx, `SELECT workspace FROM conversations WHERE id=?`, p.conv).Scan(&ws); err != nil {
			return err
		}
		if err = s.updateMainInput(ctx, ws, p.conv, p.receipt.ID, state, "runtime_restarted"); err != nil {
			return err
		}
	}
	return nil
}

// readRecoverableMainInputs 返回前关闭游标并释放唯一数据库连接，写循环不持有读游标。
func (s *Store) readRecoverableMainInputs(ctx context.Context) (inputs []recoverableMainInput, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT conversation,document FROM main_inputs WHERE json_extract(document,'$.state') IN ('received','accepted','unknown')`)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var p recoverableMainInput
		var raw []byte
		if err = rows.Scan(&p.conv, &raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &p.receipt); err != nil {
			return nil, err
		}
		inputs = append(inputs, p)
	}
	return inputs, rows.Err()
}

func mainInputStateUnchanged(current, next string) bool {
	return current == api.MainInputDelivered || current == next || ((current == api.MainInputCancelled || current == api.MainInputFailed) && next != api.MainInputDelivered)
}
