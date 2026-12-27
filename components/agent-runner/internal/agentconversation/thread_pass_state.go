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

const (
	defaultMaxThreadPasses = 3
	maxThreadPassResumes   = 3
	threadPassLeaseTTL     = 60 * time.Second
)

type nativePassFrameData struct {
	Pass            int    `json:"pass"`
	MaxPasses       int    `json:"maxPasses"`
	NativeSessionID string `json:"nativeSessionId"`
	TaskStatus      string `json:"taskStatus"`
}

func (s *Store) applyThreadPassNativeFrame(ctx context.Context, tx *sql.Tx, conv string, t api.Turn, event native.Event, now time.Time) error {
	switch event.Kind {
	case "session":
		return s.recordThreadSessionFrame(ctx, tx, conv, t, event.NativeSessionID, now)
	case "native_pass":
		return s.recordThreadPassFrame(ctx, tx, conv, t, event, now)
	default:
		return nil
	}
}

func (s *Store) isExecutionThreadTx(ctx context.Context, q queryer, ws, conv, workMode string) (bool, error) {
	if workMode == "plan" {
		return false, nil
	}
	c, err := s.conversation(ctx, q, ws, conv)
	if err != nil || c.ThreadID == "" || c.ThreadID != c.ID {
		return false, err
	}
	th, err := s.thread(ctx, q, ws, c.ThreadID)
	if err != nil {
		return false, err
	}
	return th.ID == c.ID && th.NativeLoopAllowed && th.State == api.ThreadActive && !th.Archived, nil
}

func loadThreadPassState(ctx context.Context, q queryer, turnID string) (api.ThreadPassState, bool, error) {
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT document FROM thread_pass_states WHERE turn=?`, turnID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return api.ThreadPassState{}, false, nil
	}
	if err != nil {
		return api.ThreadPassState{}, false, err
	}
	var state api.ThreadPassState
	if json.Unmarshal(raw, &state) != nil {
		return api.ThreadPassState{}, false, ErrInvalid
	}
	return state, true, nil
}

func saveThreadPassState(ctx context.Context, tx *sql.Tx, state api.ThreadPassState) error {
	pending := 0
	if state.ResumePending {
		pending = 1
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO thread_pass_states(turn,conversation,workspace,resume_pending,document) VALUES(?,?,?,?,?)
		 ON CONFLICT(turn) DO UPDATE SET resume_pending=excluded.resume_pending,document=excluded.document`,
		state.TurnID, state.ConversationID, state.WorkspaceID, pending, encode(state),
	)
	return err
}

func (s *Store) recordThreadSessionFrame(ctx context.Context, tx *sql.Tx, conv string, t api.Turn, sessionID string, now time.Time) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	enabled, err := s.isExecutionThreadTx(ctx, tx, t.WorkspaceID, conv, t.WorkMode)
	if err != nil || !enabled {
		return err
	}
	state, err := loadOrInitThreadPassState(ctx, tx, t.ID, conv, t.WorkspaceID)
	if err != nil {
		return err
	}
	state.NativeSessionID = sessionID
	state.ResumePending = false
	state.LeaseUntil = time.Time{}
	state.CurrentPass = min(max(state.CompletedPasses+1, 1), state.MaxPasses)
	state.UpdatedAt = now
	return saveThreadPassState(ctx, tx, state)
}

func loadOrInitThreadPassState(ctx context.Context, tx *sql.Tx, turnID, conv, ws string) (api.ThreadPassState, error) {
	state, found, err := loadThreadPassState(ctx, tx, turnID)
	if err != nil {
		return api.ThreadPassState{}, err
	}
	if !found {
		state = api.ThreadPassState{
			TurnID:         turnID,
			ConversationID: conv,
			WorkspaceID:    ws,
			MaxPasses:      defaultMaxThreadPasses,
		}
	}
	if state.MaxPasses <= 0 {
		state.MaxPasses = defaultMaxThreadPasses
	}
	return state, nil
}

func parseNativePassFrame(raw json.RawMessage) (nativePassFrameData, bool) {
	if len(raw) == 0 {
		return nativePassFrameData{}, false
	}
	var frame nativePassFrameData
	if err := json.Unmarshal(raw, &frame); err != nil {
		return nativePassFrameData{}, false
	}
	if frame.Pass < 1 || frame.MaxPasses < 1 {
		return nativePassFrameData{}, false
	}
	return frame, true
}

func (s *Store) recordThreadPassFrame(ctx context.Context, tx *sql.Tx, conv string, t api.Turn, event native.Event, now time.Time) error {
	frame, ok := parseNativePassFrame(event.Data)
	if !ok {
		return nil
	}
	enabled, err := s.isExecutionThreadTx(ctx, tx, t.WorkspaceID, conv, t.WorkMode)
	if err != nil || !enabled {
		return err
	}
	state, err := loadOrInitThreadPassState(ctx, tx, t.ID, conv, t.WorkspaceID)
	if err != nil {
		return err
	}
	applyPassFrameToState(&state, frame, now)
	return saveThreadPassState(ctx, tx, state)
}

func applyPassFrameToState(state *api.ThreadPassState, frame nativePassFrameData, now time.Time) {
	state.CompletedPasses = frame.Pass
	state.MaxPasses = frame.MaxPasses
	if sessionID := strings.TrimSpace(frame.NativeSessionID); sessionID != "" {
		state.NativeSessionID = sessionID
	}
	state.LastTaskStatus = frame.TaskStatus
	state.ResumePending = false
	state.LeaseUntil = time.Time{}
	state.CurrentPass = frame.Pass
	if frame.TaskStatus == "continue" && frame.Pass < frame.MaxPasses {
		state.CurrentPass = frame.Pass + 1
	}
	state.UpdatedAt = now
}

func (s *Store) clearThreadPassResumeTx(ctx context.Context, tx *sql.Tx, turnID string, now time.Time) error {
	state, found, err := loadThreadPassState(ctx, tx, turnID)
	if err != nil || !found || (!state.ResumePending && state.LeaseUntil.IsZero()) {
		return err
	}
	state.ResumePending = false
	state.LeaseUntil = time.Time{}
	state.UpdatedAt = now
	return saveThreadPassState(ctx, tx, state)
}

func threadPassResumableState(state api.ThreadPassState) bool {
	return state.CompletedPasses >= 1 &&
		state.MaxPasses == defaultMaxThreadPasses &&
		state.CompletedPasses < state.MaxPasses &&
		state.LastTaskStatus == "continue" &&
		strings.TrimSpace(state.NativeSessionID) != "" &&
		state.ResumeCount < maxThreadPassResumes
}

func (s *Store) hasPendingTurnQuestionTx(ctx context.Context, tx *sql.Tx, turnID string) (bool, error) {
	var count int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM user_questions WHERE turn=? AND state='pending'`, turnID).Scan(&count)
	return count > 0, err
}

func (s *Store) canMarkThreadPassResumableTx(ctx context.Context, tx *sql.Tx, ws, conv, turnID string) (bool, error) {
	t, err := s.turn(ctx, tx, ws, conv, turnID)
	if err != nil || t.Status != "running" {
		return false, err
	}
	enabled, err := s.isExecutionThreadTx(ctx, tx, ws, conv, t.WorkMode)
	if errors.Is(err, ErrConflict) || errors.Is(err, ErrNotFound) || errors.Is(err, ErrForbidden) {
		return false, nil
	}
	if err != nil || !enabled {
		return false, err
	}
	asking, err := s.hasPendingTurnQuestionTx(ctx, tx, turnID)
	return err == nil && !asking, err
}

func (s *Store) markThreadPassResumePending(ctx context.Context, ws, conv, turnID string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	allowed, err := s.canMarkThreadPassResumableTx(ctx, tx, ws, conv, turnID)
	if err != nil || !allowed {
		return false, err
	}
	state, found, err := loadThreadPassState(ctx, tx, turnID)
	if err != nil || !found || !threadPassResumableState(state) {
		return false, err
	}
	state.ResumePending = true
	state.CurrentPass = state.CompletedPasses + 1
	state.LeaseUntil = time.Time{}
	state.UpdatedAt = time.Now().UTC()
	if err = saveThreadPassState(ctx, tx, state); err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func (s *Store) PrepareThreadMemberWait(ctx context.Context, ws, conv, turnID, nativeSessionID string, pass int) (api.ThreadMemberWait, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return api.ThreadMemberWait{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	allowed, err := s.canMarkThreadPassResumableTx(ctx, tx, ws, conv, turnID)
	if err != nil || !allowed {
		return api.ThreadMemberWait{}, false, err
	}
	var pendingPerms int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM permission_requests WHERE conversation=? AND turn=? AND state='pending'`, conv, turnID).Scan(&pendingPerms); err != nil {
		return api.ThreadMemberWait{}, false, err
	}
	if pendingPerms > 0 {
		return api.ThreadMemberWait{}, false, nil
	}
	t, err := s.turn(ctx, tx, ws, conv, turnID)
	if err != nil {
		return api.ThreadMemberWait{}, false, err
	}
	wait, ok, err := threadwait.PrepareTx(ctx, tx, t, nativeSessionID, pass)
	if err != nil || !ok {
		return wait, ok, err
	}
	if err = tx.Commit(); err != nil {
		return api.ThreadMemberWait{}, false, err
	}
	return wait, true, nil
}

func (s *Store) GetThreadMemberWait(ctx context.Context, ws, conv, turnID string) (api.ThreadMemberWait, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return api.ThreadMemberWait{}, err
	}
	defer func() { _ = tx.Rollback() }()
	wait, err := threadwait.GetByTurnTx(ctx, tx, ws, conv, turnID)
	if errors.Is(err, threadwait.ErrNotFound) {
		return api.ThreadMemberWait{}, ErrNotFound
	}
	if err != nil {
		return api.ThreadMemberWait{}, err
	}
	return wait, tx.Commit()
}
