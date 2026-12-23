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

// ThreadPassState 读取指定 Turn 的多 Pass 检查点状态。
func (s *Store) ThreadPassState(ctx context.Context, ws, conv, turnID string) (api.ThreadPassState, error) {
	if !validID(ws) || !validID(conv) || !validID(turnID) {
		return api.ThreadPassState{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return api.ThreadPassState{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = s.turn(ctx, tx, ws, conv, turnID); err != nil {
		return api.ThreadPassState{}, err
	}
	state, found, err := loadThreadPassState(ctx, tx, turnID)
	if err != nil {
		return api.ThreadPassState{}, err
	}
	if !found {
		return api.ThreadPassState{}, ErrNotFound
	}
	return state, tx.Commit()
}

// ClaimThreadPassResumes 领取待恢复且租约到期的 Project Thread Pass 检查点。
func (s *Store) ClaimThreadPassResumes(ctx context.Context, now time.Time) ([]api.ThreadPassResumeClaim, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	candidates, err := loadPendingPassResumeCandidates(ctx, tx)
	if err != nil {
		return nil, err
	}
	claims, err := s.claimPendingPassCandidatesTx(ctx, tx, candidates, now)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return claims, nil
}

func loadPendingPassResumeCandidates(ctx context.Context, tx *sql.Tx) ([]api.ThreadPassState, error) {
	rows, err := tx.QueryContext(ctx, `SELECT s.document FROM thread_pass_states s
		JOIN turns t ON t.id=s.turn JOIN conversations c ON c.id=s.conversation
		JOIN project_threads th ON th.id=c.id JOIN projects p ON p.id=th.project
		WHERE s.resume_pending=1 AND t.status='running' AND c.deleted=0
		AND th.state='active' AND p.archived=0 AND COALESCE(json_extract(th.document,'$.archived'),0)=0
		AND NOT EXISTS(SELECT 1 FROM project_purges pu WHERE pu.project=p.id)
		ORDER BY s.turn LIMIT 16`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var states []api.ThreadPassState
	for rows.Next() {
		var raw []byte
		var state api.ThreadPassState
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if json.Unmarshal(raw, &state) != nil {
			return nil, ErrInvalid
		}
		states = append(states, state)
	}
	return states, rows.Err()
}

func (s *Store) claimPendingPassCandidatesTx(ctx context.Context, tx *sql.Tx, candidates []api.ThreadPassState, now time.Time) ([]api.ThreadPassResumeClaim, error) {
	claims := make([]api.ThreadPassResumeClaim, 0, min(len(candidates), 8))
	for _, state := range candidates {
		if len(claims) >= 8 {
			break
		}
		if state.LeaseUntil.After(now) || !threadPassResumableState(state) {
			continue
		}
		claim, ok, err := s.buildThreadPassClaimTx(ctx, tx, state, now)
		if err != nil {
			return nil, err
		}
		if ok {
			claims = append(claims, claim)
		}
	}
	return claims, nil
}

func (s *Store) buildThreadPassClaimTx(ctx context.Context, tx *sql.Tx, state api.ThreadPassState, now time.Time) (api.ThreadPassResumeClaim, bool, error) {
	c, t, ok, err := s.loadClaimableThreadTurnTx(ctx, tx, state)
	if err != nil || !ok {
		return api.ThreadPassResumeClaim{}, false, err
	}
	m, err := loadTurnMessageTx(ctx, tx, state.ConversationID, t.MessageID)
	if err != nil {
		return api.ThreadPassResumeClaim{}, false, err
	}
	state.Fence++
	state.LeaseUntil = now.Add(threadPassLeaseTTL)
	state.UpdatedAt = now
	if err = saveThreadPassState(ctx, tx, state); err != nil {
		return api.ThreadPassResumeClaim{}, false, err
	}
	return api.ThreadPassResumeClaim{State: state, Conversation: c, Turn: t, Message: m}, true, nil
}

func (s *Store) loadClaimableThreadTurnTx(ctx context.Context, tx *sql.Tx, state api.ThreadPassState) (api.Conversation, api.Turn, bool, error) {
	c, err := s.conversation(ctx, tx, state.WorkspaceID, state.ConversationID)
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrConflict) || errors.Is(err, ErrForbidden) {
		return api.Conversation{}, api.Turn{}, false, nil
	}
	if err != nil {
		return api.Conversation{}, api.Turn{}, false, err
	}
	t, err := s.turn(ctx, tx, state.WorkspaceID, state.ConversationID, state.TurnID)
	if err != nil || t.Status != "running" {
		return api.Conversation{}, api.Turn{}, false, err
	}
	enabled, err := s.isExecutionThreadTx(ctx, tx, state.WorkspaceID, state.ConversationID, t.WorkMode)
	if err != nil || !enabled {
		return api.Conversation{}, api.Turn{}, false, err
	}
	return c, t, true, nil
}

func loadTurnMessageTx(ctx context.Context, tx *sql.Tx, conv, messageID string) (api.Message, error) {
	var raw []byte
	if err := tx.QueryRowContext(ctx, `SELECT document FROM messages WHERE id=? AND conversation=?`, messageID, conv).Scan(&raw); err != nil {
		return api.Message{}, err
	}
	var m api.Message
	if json.Unmarshal(raw, &m) != nil {
		return api.Message{}, ErrInvalid
	}
	return m, nil
}

// ConsumeThreadPassResume 核验租约围栏并原子消费待恢复检查点，返回可信恢复参数。
func (s *Store) ConsumeThreadPassResume(ctx context.Context, ws, conv, turnID string, fence uint64, runtimeID string, accept *api.Accept) (native.ThreadPassResume, error) {
	now := time.Now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return native.ThreadPassResume{}, err
	}
	defer func() { _ = tx.Rollback() }()
	state, lastSeq, err := s.consumeThreadPassStateTx(ctx, tx, ws, conv, turnID, fence, runtimeID, accept, now)
	if err != nil {
		return native.ThreadPassResume{}, err
	}
	if err = tx.Commit(); err != nil {
		return native.ThreadPassResume{}, err
	}
	return native.ThreadPassResume{
		StartPass:           state.CurrentPass,
		MaxPasses:           state.MaxPasses,
		NativeSessionID:     state.NativeSessionID,
		AfterNativeSequence: lastSeq,
	}, nil
}

func (s *Store) consumeThreadPassStateTx(ctx context.Context, tx *sql.Tx, ws, conv, turnID string, fence uint64, runtimeID string, accept *api.Accept, now time.Time) (api.ThreadPassState, uint64, error) {
	state, err := s.validateThreadPassConsumeTx(ctx, tx, ws, conv, turnID, fence, runtimeID, accept, now)
	if err != nil {
		return api.ThreadPassState{}, 0, err
	}
	lastSeq, err := lastNativeSequence(ctx, tx, conv, turnID)
	if err != nil {
		return api.ThreadPassState{}, 0, err
	}
	state.ResumePending = false
	state.ResumeCount++
	state.CurrentPass = state.CompletedPasses + 1
	state.LeaseUntil = time.Time{}
	state.UpdatedAt = now
	return state, lastSeq, saveThreadPassState(ctx, tx, state)
}

func (s *Store) validateThreadPassConsumeTx(ctx context.Context, tx *sql.Tx, ws, conv, turnID string, fence uint64, runtimeID string, accept *api.Accept, now time.Time) (api.ThreadPassState, error) {
	if err := s.threadWritable(ctx, tx, ws, conv, true); err != nil {
		return api.ThreadPassState{}, err
	}
	c, t, err := s.loadConsumableTurnTx(ctx, tx, ws, conv, turnID, runtimeID, accept)
	if err != nil {
		return api.ThreadPassState{}, err
	}
	_ = c
	enabled, err := s.isExecutionThreadTx(ctx, tx, ws, conv, t.WorkMode)
	if err != nil || !enabled {
		return api.ThreadPassState{}, errors.Join(ErrConflict, err)
	}
	state, found, err := loadThreadPassState(ctx, tx, turnID)
	if err != nil {
		return api.ThreadPassState{}, err
	}
	if !validPendingResumeState(state, found, fence, now) {
		return api.ThreadPassState{}, ErrConflict
	}
	return state, nil
}

func (s *Store) loadConsumableTurnTx(ctx context.Context, tx *sql.Tx, ws, conv, turnID, runtimeID string, accept *api.Accept) (api.Conversation, api.Turn, error) {
	c, err := s.conversation(ctx, tx, ws, conv)
	if err != nil {
		return api.Conversation{}, api.Turn{}, err
	}
	t, err := s.turn(ctx, tx, ws, conv, turnID)
	if err != nil {
		return api.Conversation{}, api.Turn{}, err
	}
	if t.Status != "running" || c.RuntimeID != runtimeID {
		return c, t, ErrConflict
	}
	if accept != nil && (digest(t.Model) != digest(accept.Turn.Model) || t.RequestSHA256 != accept.Turn.RequestSHA256) {
		return c, t, ErrConflict
	}
	return c, t, nil
}

func validPendingResumeState(state api.ThreadPassState, found bool, fence uint64, now time.Time) bool {
	return found && state.ResumePending && state.Fence != 0 && state.Fence == fence &&
		state.LeaseUntil.After(now) && threadPassResumableState(state)
}

// VerifyRunningThreadPassResume 在恢复队列或容量准入前验证原 Turn 与检查点仍可继续。
func (s *Store) VerifyRunningThreadPassResume(ctx context.Context, ws, conv, turnID string, expected native.ThreadPassResume) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = s.verifyRunningThreadPassTx(ctx, tx, ws, conv, turnID, expected); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) verifyRunningThreadPassTx(ctx context.Context, tx *sql.Tx, ws, conv, turnID string, expected native.ThreadPassResume) error {
	if err := s.threadWritable(ctx, tx, ws, conv, true); err != nil {
		return err
	}
	t, err := s.turn(ctx, tx, ws, conv, turnID)
	if err != nil {
		return err
	}
	enabled, err := s.isExecutionThreadTx(ctx, tx, ws, conv, t.WorkMode)
	if err != nil {
		return err
	}
	if t.Status != "running" || !enabled {
		return ErrConflict
	}
	if err = resumeTurnReady(ctx, tx, conv, turnID); err != nil {
		return err
	}
	state, found, err := loadThreadPassState(ctx, tx, turnID)
	if err != nil {
		return err
	}
	if !matchesResumedCheckpoint(state, found, expected) {
		return ErrConflict
	}
	return nil
}

func matchesResumedCheckpoint(state api.ThreadPassState, found bool, expected native.ThreadPassResume) bool {
	return found && !state.ResumePending && state.CurrentPass == expected.StartPass &&
		state.MaxPasses == expected.MaxPasses && state.NativeSessionID == expected.NativeSessionID
}

func resumeTurnReady(ctx context.Context, tx *sql.Tx, conv, turnID string) error {
	qState, err := readQueueState(ctx, tx, conv)
	if err != nil {
		return err
	}
	if qState.Paused || qState.EditingTurnID != "" {
		return ErrActive
	}
	var otherRunning int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM turns WHERE conversation=? AND id<>? AND status='running'`, conv, turnID).Scan(&otherRunning); err != nil {
		return err
	}
	if otherRunning > 0 {
		return ErrActive
	}
	return nil
}

func validThreadPassStartRequest(q api.Request, generation uint64) (api.ThreadPassResumeStart, bool) {
	if !validThreadPassStartScope(q) || !validThreadPassStartNative(q, generation) {
		return api.ThreadPassResumeStart{}, false
	}
	var start api.ThreadPassResumeStart
	if json.Unmarshal(q.Value, &start) != nil || start.Fence == 0 {
		return api.ThreadPassResumeStart{}, false
	}
	return start, true
}

func validThreadPassStartScope(q api.Request) bool {
	return q.Native != nil && validID(q.WorkspaceID) && validID(q.ConversationID) && validID(q.TurnID)
}

func validThreadPassStartNative(q api.Request, generation uint64) bool {
	if q.Native.RuntimeGeneration != generation || q.Native.MemberID != "" {
		return false
	}
	if q.Native.TimeoutSeconds < 0 || q.Native.TimeoutSeconds > 3600 {
		return false
	}
	return q.Native.WorkspaceID == q.WorkspaceID &&
		q.Native.ConversationID == q.ConversationID &&
		q.Native.TurnID == q.TurnID
}

func (s *Server) startThreadPassResume(ctx context.Context, q api.Request) (api.ThreadPassState, error) {
	start, ok := validThreadPassStartRequest(q, s.generation)
	if !ok {
		return api.ThreadPassState{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return api.ThreadPassState{}, ErrConflict
	}
	if _, running := s.running[q.TurnID]; running {
		return api.ThreadPassState{}, ErrActive
	}
	resume, err := s.store.ConsumeThreadPassResume(ctx, q.WorkspaceID, q.ConversationID, q.TurnID, start.Fence, q.Native.RuntimeID, q.Accept)
	if err != nil {
		return api.ThreadPassState{}, err
	}
	runReq := *q.Native
	runReq.ThreadPassResume = &resume
	s.launch(ctx, runReq)
	return s.store.ThreadPassState(ctx, q.WorkspaceID, q.ConversationID, q.TurnID)
}
