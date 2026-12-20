package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type mainInputAdmissionKey struct{}
type mainTurnStopKey struct{}

var ErrMainInputUnsupported = errors.New("main_input.unsupported")
var ErrMainInputConfiguration = errors.New("main_input.configuration_conflict")

// AcceptMainInput 复用普通受理的校验与幂等事务；输入归属由事务内的活动执行决定。
// idle -> 原普通受理；busy -> 同一主执行上的独立持久消息，不启动第二个执行。
func (s *Store) AcceptMainInput(ctx context.Context, in api.Accept, key string) (api.Acceptance, bool, error) {
	if in.Message.Role != "user" || in.Message.Action != "" || in.CollaborationBatchID != "" || in.UserThreadContinuation != nil || in.ThreadSourceTurnID != "" || in.ThreadSourceMessageID != "" || in.ThreadWorkItemID != "" || in.ThreadOperationRevision != 0 || in.Turn.RetrySourceTurnID != "" {
		return api.Acceptance{}, false, ErrForbidden
	}
	return s.Accept(context.WithValue(ctx, mainInputAdmissionKey{}, true), in, key)
}

func (s *Store) initMainInputs(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS main_inputs(id TEXT PRIMARY KEY,conversation TEXT NOT NULL REFERENCES conversations(id),turn TEXT NOT NULL REFERENCES turns(id),document BLOB NOT NULL)`)
	return err
}

func (s *Store) validateMainInputConversation(ctx context.Context, tx *sql.Tx, c api.Conversation) error {
	if c.Type != "agent_session" || c.ProjectID == "" || c.ThreadID != "" || c.ProjectRole == "discussion" {
		return ErrForbidden
	}
	project, err := s.project(ctx, tx, c.WorkspaceID, c.ProjectID, true)
	if err != nil {
		return err
	}
	if project.MainConversationID != c.ID {
		return ErrForbidden
	}
	return nil
}

func (s *Store) acceptMainInputTx(ctx context.Context, tx *sql.Tx, c api.Conversation, m api.Message, candidate api.Turn, key, fingerprint string, modeChanged bool) (api.Acceptance, bool, error) {
	if err := s.validateMainInputConversation(ctx, tx, c); err != nil {
		return api.Acceptance{}, false, err
	}
	active, found, err := activeMainInputTurn(ctx, tx, c.ID)
	if err != nil || !found {
		return api.Acceptance{}, false, err
	}
	if modeChanged {
		return api.Acceptance{}, false, ErrMainInputConfiguration
	}
	if err = validateBusyMainInput(ctx, tx, c, m, active, candidate); err != nil {
		return api.Acceptance{}, false, err
	}
	return persistMainInputTx(ctx, tx, c, m, active, key, fingerprint)
}

func activeMainInputTurn(ctx context.Context, tx *sql.Tx, conv string) (api.Turn, bool, error) {
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT document FROM turns WHERE conversation=? AND status IN ('queued','running') ORDER BY CASE status WHEN 'running' THEN 0 ELSE 1 END,ordinal LIMIT 1`, conv).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return api.Turn{}, false, nil
	}
	if err != nil {
		return api.Turn{}, false, err
	}
	var active api.Turn
	err = json.Unmarshal(raw, &active)
	return active, true, err
}

func validateBusyMainInput(ctx context.Context, tx *sql.Tx, c api.Conversation, m api.Message, active, candidate api.Turn) error {
	if c.RuntimeID != "pi" {
		return ErrMainInputUnsupported
	}
	if !sameMainInputConfiguration(active, candidate) {
		return ErrMainInputConfiguration
	}
	if err := validateMainInputSkills(ctx, tx, c.ID, active.MessageID, m); err != nil {
		return err
	}
	state, err := readQueueState(ctx, tx, c.ID)
	if err != nil {
		return err
	}
	if state.Paused || state.EditingTurnID != "" {
		return ErrActive
	}
	return nil
}

// persistMainInputTx 保持消息、回执、事件、Turn、会话与幂等响应的原子写入顺序。
func persistMainInputTx(ctx context.Context, tx *sql.Tx, c api.Conversation, m api.Message, active api.Turn, key, fingerprint string) (api.Acceptance, bool, error) {
	var err error
	now := time.Now().UTC()
	receipt := api.MainInputReceipt{ID: m.ID, MessageID: m.ID, TurnID: active.ID, State: api.MainInputReceived, CreatedAt: now, UpdatedAt: now}
	m.TurnID, m.Action, m.MainInput, m.DeliveredAt = active.ID, "main_input", &receipt, nil
	var ordinal int64
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(ordinal),0)+2 FROM messages WHERE conversation=?`, c.ID).Scan(&ordinal); err != nil {
		return api.Acceptance{}, false, err
	}
	m.Ordinal = ordinal
	if _, err = tx.ExecContext(ctx, `INSERT INTO messages(id,conversation,document,ordinal) VALUES(?,?,?,?)`, m.ID, c.ID, encode(m), ordinal); err != nil {
		return api.Acceptance{}, false, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO main_inputs(id,conversation,turn,document) VALUES(?,?,?,?)`, receipt.ID, c.ID, active.ID, encode(receipt)); err != nil {
		return api.Acceptance{}, false, err
	}
	payload := struct {
		api.MainInputReceipt
		Message api.Message `json:"message"`
	}{MainInputReceipt: receipt, Message: m}
	e := api.Event{TurnID: active.ID, Sequence: active.NextEventSequence, Type: "main.input.received", Data: encode(payload), OccurredAt: now}
	e, err = appendEvent(ctx, tx, c.ID, e)
	if err != nil {
		return api.Acceptance{}, false, err
	}
	active.NextEventSequence++
	active.Revision++
	active.UpdatedAt = now
	if _, err = tx.ExecContext(ctx, `UPDATE turns SET document=? WHERE id=?`, encode(active), active.ID); err != nil {
		return api.Acceptance{}, false, err
	}
	c.UpdatedAt = now
	if _, err = tx.ExecContext(ctx, `UPDATE conversations SET document=? WHERE id=?`, encode(c), c.ID); err != nil {
		return api.Acceptance{}, false, err
	}
	a := api.Acceptance{Conversation: c, Message: m, Turn: active, MainInput: &receipt, Events: []api.Event{e}}
	if _, err = tx.ExecContext(ctx, `INSERT INTO requests(workspace,key,digest,conversation,response) VALUES(?,?,?,?,?)`, c.WorkspaceID, key, fingerprint, c.ID, encode(a)); err != nil {
		return api.Acceptance{}, false, err
	}
	if err = tx.Commit(); err != nil {
		return api.Acceptance{}, false, err
	}
	return a, true, nil
}

func sameMainInputConfiguration(active, candidate api.Turn) bool {
	return digest(active.Model) == digest(candidate.Model) && digest(active.Thinking) == digest(candidate.Thinking) && digest(active.MCPSelection) == digest(candidate.MCPSelection) && normalizedInputWorkMode(active.WorkMode) == normalizedInputWorkMode(candidate.WorkMode) && candidate.RetrySourceTurnID == ""
}

func (s *Store) stopMainTurn(ctx context.Context, ws, conv, id string, revision uint64) (api.Turn, api.Event, error) {
	return s.Cancel(context.WithValue(ctx, mainTurnStopKey{}, true), ws, conv, id, revision)
}

func normalizedInputWorkMode(mode string) string {
	if mode == "" {
		return "default"
	}
	return mode
}

func validateMainInputSkills(ctx context.Context, tx *sql.Tx, conv, original string, input api.Message) error {
	var selected []json.RawMessage
	if len(input.SkillReferences) == 0 || string(input.SkillReferences) == "null" {
		return nil
	}
	if err := json.Unmarshal(input.SkillReferences, &selected); err != nil {
		return ErrInvalid
	}
	if len(selected) == 0 {
		return nil
	}
	var raw []byte
	if err := tx.QueryRowContext(ctx, `SELECT document FROM messages WHERE id=? AND conversation=?`, original, conv).Scan(&raw); err != nil {
		return err
	}
	var source api.Message
	if err := json.Unmarshal(raw, &source); err != nil {
		return err
	}
	if digest(source.SkillReferences) != digest(input.SkillReferences) {
		return ErrMainInputConfiguration
	}
	return nil
}
