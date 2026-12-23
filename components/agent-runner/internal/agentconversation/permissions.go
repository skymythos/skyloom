package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const (
	permissionStatePending   = "pending"
	permissionStateApproved  = "approved"
	permissionStateDenied    = "denied"
	permissionStateResolved  = "resolved"
	permissionStateCancelled = "cancelled"

	permissionWaitWaiting     = "waiting"
	permissionWaitReturned    = "returned"
	permissionWaitInterrupted = "interrupted"

	FailureCodePermissionInterrupted = "permission_interrupted"
)

type permissionRecord struct {
	ID             string                    `json:"id"`
	WorkspaceID    string                    `json:"workspaceId"`
	ConversationID string                    `json:"conversationId"`
	TurnID         string                    `json:"turnId"`
	Title          string                    `json:"title"`
	Kind           string                    `json:"kind,omitempty"`
	ToolCallID     string                    `json:"toolCallId,omitempty"`
	ToolName       string                    `json:"toolName,omitempty"`
	Input          string                    `json:"input,omitempty"`
	Reason         string                    `json:"reason,omitempty"`
	InputSHA256    string                    `json:"inputSha256,omitempty"`
	Options        []native.PermissionOption `json:"options"`
	State          string                    `json:"state"`
	WaitState      string                    `json:"waitState"`
	WaitReason     string                    `json:"waitReason,omitempty"`
	SelectedOption string                    `json:"selectedOption,omitempty"`
	CreatedAt      time.Time                 `json:"createdAt"`
	UpdatedAt      time.Time                 `json:"updatedAt"`
}

func (s *Store) recordPermissionRequest(ctx context.Context, tx *sql.Tx, conv, ws, turnID string, perm native.Permission, now time.Time) error {
	if perm.ID == "" {
		return nil
	}
	toolName := perm.ToolName
	if toolName == "" {
		toolName = perm.Title
	}
	rec := permissionRecord{
		ID:             perm.ID,
		WorkspaceID:    ws,
		ConversationID: conv,
		TurnID:         turnID,
		Title:          perm.Title,
		Kind:           perm.Kind,
		ToolCallID:     perm.ToolCallID,
		ToolName:       toolName,
		Input:          perm.Input,
		Reason:         perm.Reason,
		InputSHA256:    perm.InputSHA256,
		Options:        append([]native.PermissionOption(nil), perm.Options...),
		State:          permissionStatePending,
		WaitState:      permissionWaitWaiting,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO permission_requests(id,conversation,turn,workspace,state,wait_state,created_at,document) VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`,
		rec.ID, rec.ConversationID, rec.TurnID, rec.WorkspaceID, rec.State, rec.WaitState, now.UnixNano(), encode(rec),
	)
	return err
}

func (s *Store) markPermissionReturned(ctx context.Context, tx *sql.Tx, reqID, selectedOption string, now time.Time) error {
	if reqID == "" {
		return nil
	}
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT document FROM permission_requests WHERE id=?`, reqID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var rec permissionRecord
	if json.Unmarshal(raw, &rec) != nil {
		return ErrInvalid
	}
	if rec.State == permissionStatePending {
		rec.State = permissionStateResolved
	}
	rec.WaitState = permissionWaitReturned
	if selectedOption != "" {
		rec.SelectedOption = selectedOption
	}
	rec.UpdatedAt = now
	_, err = tx.ExecContext(ctx, `UPDATE permission_requests SET state=?,wait_state=?,document=? WHERE id=?`, rec.State, rec.WaitState, encode(rec), rec.ID)
	return err
}

func loadWaitingPermissions(ctx context.Context, tx *sql.Tx, ws, conv, turnID string) ([]permissionRecord, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT document FROM permission_requests WHERE workspace=? AND conversation=? AND turn=? AND wait_state=?`,
		ws, conv, turnID, permissionWaitWaiting,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var records []permissionRecord
	for rows.Next() {
		var raw []byte
		var rec permissionRecord
		if rows.Scan(&raw) != nil || json.Unmarshal(raw, &rec) != nil {
			return nil, ErrInvalid
		}
		records = append(records, rec)
	}
	return records, rows.Err()
}

// InterruptPermissionWaits 冻结 Turn 上尚未返回的工具审批，在休眠/重启后保留 pending 等待后续继续。
func (s *Store) InterruptPermissionWaits(ctx context.Context, tx *sql.Tx, ws, conv, turnID, reason string) error {
	records, err := loadWaitingPermissions(ctx, tx, ws, conv, turnID)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	for _, rec := range records {
		rec.WaitState = permissionWaitInterrupted
		rec.WaitReason = reason
		if reason != FailureCodePermissionInterrupted && rec.State == permissionStatePending {
			rec.State = permissionStateCancelled
		}
		rec.UpdatedAt = now
		if _, err = tx.ExecContext(ctx, `UPDATE permission_requests SET state=?,wait_state=?,document=? WHERE id=?`, rec.State, rec.WaitState, encode(rec), rec.ID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) hasWaitingPermission(ctx context.Context, ws, conv, turnID string) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM permission_requests WHERE workspace=? AND conversation=? AND turn=? AND state=? AND wait_state=?)`,
		ws, conv, turnID, permissionStatePending, permissionWaitWaiting,
	).Scan(&exists)
	if err != nil || exists {
		return exists, err
	}
	// 兼容升级前仅有 events 而无 permission_requests 投影的历史 Turn。
	err = s.db.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM events e WHERE e.conversation=? AND e.turn=?
		AND json_extract(e.document,'$.type')='agent.acp' AND json_extract(e.document,'$.data.kind')='permission'
		AND NOT EXISTS(SELECT 1 FROM events resolved WHERE resolved.turn=e.turn AND resolved.sequence>e.sequence
			AND json_extract(resolved.document,'$.type')='agent.acp'
			AND json_extract(resolved.document,'$.data.kind') IN ('permission','permission_resolved')
			AND json_extract(resolved.document,'$.data.permission.id')=json_extract(e.document,'$.data.permission.id'))
	)`, conv, turnID).Scan(&exists)
	return exists, err
}

func (s *Store) FailPermissionInterrupted(ctx context.Context, ws, conv, id string) error {
	return s.failDirectOrInterrupted(ctx, ws, conv, id, FailureCodePermissionInterrupted, "运行环境已休眠或重启，批准上方权限请求后将自动唤醒并继续执行。")
}

func permissionCommandDigest(in native.PermissionResponse) string {
	return digest(struct {
		TurnID    string `json:"turnId"`
		RequestID string `json:"requestId"`
		OptionID  string `json:"optionId"`
	}{TurnID: in.TurnID, RequestID: in.RequestID, OptionID: in.OptionID})
}

type permissionQueryable interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (s *Store) lookupPermissionCommand(ctx context.Context, q permissionQueryable, ws, key, cmdDigest string) (api.PermissionResolution, bool, error) {
	var savedDigest string
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT digest,response FROM permission_commands WHERE workspace=? AND key=?`, ws, key).Scan(&savedDigest, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return api.PermissionResolution{}, false, nil
	}
	if err != nil {
		return api.PermissionResolution{}, false, err
	}
	if savedDigest != cmdDigest {
		return api.PermissionResolution{}, false, ErrConflict
	}
	var res api.PermissionResolution
	if json.Unmarshal(raw, &res) != nil {
		return api.PermissionResolution{}, false, ErrInvalid
	}
	return res, true, nil
}

func loadPermissionRecordForTurn(ctx context.Context, q permissionQueryable, ws, conv, turnID, reqID string) (permissionRecord, error) {
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT document FROM permission_requests WHERE id=? AND workspace=? AND conversation=? AND turn=?`, reqID, ws, conv, turnID).Scan(&raw)
	if err == nil {
		var rec permissionRecord
		if json.Unmarshal(raw, &rec) != nil {
			return permissionRecord{}, ErrInvalid
		}
		return rec, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return permissionRecord{}, err
	}
	var docRaw []byte
	err = q.QueryRowContext(ctx, `SELECT document FROM events WHERE conversation=? AND turn=? AND json_valid(document)
		AND json_extract(document,'$.type')='agent.acp' AND json_extract(document,'$.data.kind')='permission'
		AND json_extract(document,'$.data.permission.id')=? ORDER BY sequence DESC LIMIT 1`, conv, turnID, reqID).Scan(&docRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return permissionRecord{}, ErrConflict
	}
	if err != nil {
		return permissionRecord{}, err
	}
	var ev api.Event
	var nv native.Event
	if json.Unmarshal(docRaw, &ev) != nil || json.Unmarshal(ev.Data, &nv) != nil || nv.Permission == nil {
		return permissionRecord{}, ErrInvalid
	}
	toolName := nv.Permission.ToolName
	if toolName == "" {
		toolName = nv.Permission.Title
	}
	return permissionRecord{
		ID:             nv.Permission.ID,
		WorkspaceID:    ws,
		ConversationID: conv,
		TurnID:         turnID,
		Title:          nv.Permission.Title,
		Kind:           nv.Permission.Kind,
		ToolCallID:     nv.Permission.ToolCallID,
		ToolName:       toolName,
		Input:          nv.Permission.Input,
		Reason:         nv.Permission.Reason,
		InputSHA256:    nv.Permission.InputSHA256,
		Options:        nv.Permission.Options,
		State:          permissionStatePending,
		WaitState:      permissionWaitInterrupted,
		CreatedAt:      ev.OccurredAt,
		UpdatedAt:      ev.OccurredAt,
	}, nil
}

func findPermissionOption(options []native.PermissionOption, optionID string) *native.PermissionOption {
	for i := range options {
		if options[i].ID == optionID {
			return &options[i]
		}
	}
	return nil
}

func permissionHasResolvedEvent(ctx context.Context, tx *sql.Tx, turnID, reqID string) (bool, error) {
	var resolved bool
	err := tx.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM events WHERE turn=? AND json_valid(document) AND json_extract(document,'$.type')='agent.acp' AND json_extract(document,'$.data.kind')='permission_resolved' AND json_extract(document,'$.data.permission.id')=?)`,
		turnID, reqID,
	).Scan(&resolved)
	return resolved, err
}

func (s *Store) resolveInterruptedPermission(ctx context.Context, in native.PermissionResponse) (api.PermissionResolution, error) {
	cmdKey, cmdDigest := "permission:"+in.RequestID, permissionCommandDigest(in)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return api.PermissionResolution{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if cached, ok, lookupErr := s.lookupPermissionCommand(ctx, tx, in.WorkspaceID, cmdKey, cmdDigest); lookupErr != nil || ok {
		return cached, lookupErr
	}
	t, rec, matched, err := s.validateInterruptedPermission(ctx, tx, in)
	if err != nil {
		return api.PermissionResolution{}, err
	}
	res, err := s.applyInterruptedResolutionTx(ctx, tx, in, &t, &rec, matched)
	if err != nil {
		return api.PermissionResolution{}, err
	}
	if err = saveInterruptedResolutionState(ctx, tx, in, cmdKey, cmdDigest, rec, t, res); err != nil {
		return api.PermissionResolution{}, err
	}
	return res, tx.Commit()
}

func turnSupersededByLaterExecution(ctx context.Context, tx *sql.Tx, conversationID, turnID string) (bool, error) {
	var superseded bool
	err := tx.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM turns later JOIN turns cur ON cur.id=? AND cur.conversation=later.conversation WHERE later.conversation=? AND later.ordinal>cur.ordinal AND later.status IN ('running','succeeded','failed','canceled'))`,
		turnID, conversationID,
	).Scan(&superseded)
	return superseded, err
}

func (s *Store) validateInterruptedPermission(ctx context.Context, tx *sql.Tx, in native.PermissionResponse) (api.Turn, permissionRecord, *native.PermissionOption, error) {
	t, err := s.turn(ctx, tx, in.WorkspaceID, in.ConversationID, in.TurnID)
	if err != nil {
		return t, permissionRecord{}, nil, err
	}
	if t.Status != "failed" || t.FailureCode != FailureCodePermissionInterrupted {
		return t, permissionRecord{}, nil, ErrConflict
	}
	superseded, err := turnSupersededByLaterExecution(ctx, tx, in.ConversationID, in.TurnID)
	if err != nil || superseded {
		if err == nil {
			err = ErrConflict
		}
		return t, permissionRecord{}, nil, err
	}
	rec, err := loadPermissionRecordForTurn(ctx, tx, in.WorkspaceID, in.ConversationID, in.TurnID, in.RequestID)
	if err != nil {
		return t, rec, nil, err
	}
	if rec.State != permissionStatePending {
		return t, rec, nil, ErrConflict
	}
	resolved, err := permissionHasResolvedEvent(ctx, tx, in.TurnID, in.RequestID)
	if err != nil || resolved {
		if err == nil {
			err = ErrConflict
		}
		return t, rec, nil, err
	}
	matched := findPermissionOption(rec.Options, in.OptionID)
	if matched == nil {
		return t, rec, nil, ErrInvalid
	}
	return t, rec, matched, nil
}

func (s *Store) applyInterruptedResolutionTx(ctx context.Context, tx *sql.Tx, in native.PermissionResponse, t *api.Turn, rec *permissionRecord, matched *native.PermissionOption) (api.PermissionResolution, error) {
	lastSeq, err := lastNativeSequence(ctx, tx, in.ConversationID, t.ID)
	if err != nil {
		return api.PermissionResolution{}, err
	}
	now := time.Now().UTC()
	nextSeq := lastSeq + 1
	resolvedNative := native.Event{Sequence: nextSeq, Kind: "permission_resolved", Status: "selected", Permission: &native.Permission{ID: in.RequestID}}
	if _, err = appendEvent(ctx, tx, in.ConversationID, api.Event{TurnID: t.ID, Sequence: t.NextEventSequence, Type: "agent.acp", Data: encode(resolvedNative), OccurredAt: now}); err != nil {
		return api.PermissionResolution{}, err
	}
	t.NextEventSequence++
	t.Revision++
	t.UpdatedAt = now
	rec.SelectedOption = matched.ID
	rec.UpdatedAt = now
	if strings.HasPrefix(matched.Kind, "allow") {
		rec.State = permissionStateApproved
		toolName := rec.ToolName
		if toolName == "" {
			toolName = rec.Title
		}
		return api.PermissionResolution{
			Accepted:           true,
			State:              permissionStateApproved,
			WaitState:          rec.WaitState,
			ContinuationNeeded: true,
			Grant: &native.ApprovedToolGrant{
				RequestID: in.RequestID, ConversationID: in.ConversationID,
				ToolName: toolName, InputSHA256: rec.InputSHA256, OptionID: matched.ID,
			},
		}, nil
	}
	rec.State = permissionStateDenied
	t.FailureCode = "permission_denied"
	t.FailureMessage = "权限请求未获批准。"
	deniedNative := native.Event{Sequence: nextSeq + 1, Kind: "failed", ErrorCode: "permission_denied", Text: "权限请求未获批准。"}
	if _, err = appendEvent(ctx, tx, in.ConversationID, api.Event{TurnID: t.ID, Sequence: t.NextEventSequence, Type: "agent.acp", Data: encode(deniedNative), OccurredAt: now}); err != nil {
		return api.PermissionResolution{}, err
	}
	t.NextEventSequence++
	return api.PermissionResolution{Accepted: true, State: permissionStateDenied, WaitState: rec.WaitState}, nil
}

func saveInterruptedResolutionState(ctx context.Context, tx *sql.Tx, in native.PermissionResponse, cmdKey, cmdDigest string, rec permissionRecord, t api.Turn, res api.PermissionResolution) error {
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO permission_requests(id,conversation,turn,workspace,state,wait_state,created_at,document) VALUES(?,?,?,?,?,?,?,?)
		 ON CONFLICT(id) DO UPDATE SET state=excluded.state,wait_state=excluded.wait_state,document=excluded.document`,
		rec.ID, rec.ConversationID, rec.TurnID, rec.WorkspaceID, rec.State, rec.WaitState, rec.CreatedAt.UnixNano(), encode(rec),
	); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE turns SET document=?,status=? WHERE id=?`, encode(t), t.Status, t.ID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO permission_commands(workspace,key,digest,permission,response) VALUES(?,?,?,?,?)`, in.WorkspaceID, cmdKey, cmdDigest, rec.ID, encode(res))
	return err
}

func (s *Store) recordLivePermissionCommand(ctx context.Context, in native.PermissionResponse) api.PermissionResolution {
	res := api.PermissionResolution{Accepted: true, State: permissionStateResolved, WaitState: permissionWaitReturned}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return res
	}
	defer func() { _ = tx.Rollback() }()
	var raw []byte
	if tx.QueryRowContext(ctx, `SELECT document FROM permission_requests WHERE id=?`, in.RequestID).Scan(&raw) == nil {
		var rec permissionRecord
		if json.Unmarshal(raw, &rec) == nil {
			res.State = applyLivePermissionOutcome(&rec, in.OptionID, time.Now().UTC())
			_, _ = tx.ExecContext(ctx, `UPDATE permission_requests SET state=?,wait_state=?,document=? WHERE id=?`, rec.State, rec.WaitState, encode(rec), rec.ID)
		}
	}
	_, _ = tx.ExecContext(ctx, `INSERT INTO permission_commands(workspace,key,digest,permission,response) VALUES(?,?,?,?,?) ON CONFLICT(workspace,key) DO NOTHING`, in.WorkspaceID, "permission:"+in.RequestID, permissionCommandDigest(in), in.RequestID, encode(res))
	_ = tx.Commit()
	return res
}

func applyLivePermissionOutcome(rec *permissionRecord, optionID string, now time.Time) string {
	state := permissionStateResolved
	if opt := findPermissionOption(rec.Options, optionID); opt != nil {
		if strings.HasPrefix(opt.Kind, "allow") {
			state = permissionStateApproved
		} else {
			state = permissionStateDenied
		}
	}
	rec.State = state
	rec.WaitState = permissionWaitReturned
	rec.SelectedOption = optionID
	rec.UpdatedAt = now
	return state
}

func (s *Store) readTurn(ctx context.Context, ws, conv, turnID string) (api.Turn, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return api.Turn{}, err
	}
	defer func() { _ = tx.Rollback() }()
	return s.turn(ctx, tx, ws, conv, turnID)
}

func (s *Server) resolvePermission(ctx context.Context, in native.PermissionResponse) (api.PermissionResolution, error) {
	if _, err := s.store.Binding(ctx, in.WorkspaceID, in.ConversationID); err != nil {
		return api.PermissionResolution{}, err
	}
	cached, ok, err := s.store.lookupPermissionCommand(ctx, s.store.db, in.WorkspaceID, "permission:"+in.RequestID, permissionCommandDigest(in))
	if err != nil || ok {
		return cached, err
	}
	turn, err := s.store.readTurn(ctx, in.WorkspaceID, in.ConversationID, in.TurnID)
	if err != nil {
		return api.PermissionResolution{}, err
	}
	if turn.Status == "failed" && turn.FailureCode == FailureCodePermissionInterrupted {
		return s.store.resolveInterruptedPermission(ctx, in)
	}
	if turn.Status != "running" {
		return api.PermissionResolution{}, ErrConflict
	}
	return s.resolveLivePermission(ctx, in)
}

func (s *Server) resolveLivePermission(ctx context.Context, in native.PermissionResponse) (api.PermissionResolution, error) {
	permission, err := s.store.memberPermissionRequest(ctx, in)
	if err != nil {
		return api.PermissionResolution{}, err
	}
	if permission.MemberID != "" && s.memberPermission != nil {
		err = s.memberPermission(ctx, permission)
	} else {
		err = s.executor.Permission(ctx, permission)
	}
	if err == nil {
		return s.store.recordLivePermissionCommand(ctx, in), nil
	}
	// 并发重启/休眠可能把运行中的 Turn 变为 permission_interrupted，回落到持久化恢复通道。
	if refreshed, rErr := s.store.readTurn(ctx, in.WorkspaceID, in.ConversationID, in.TurnID); rErr == nil && refreshed.Status == "failed" && refreshed.FailureCode == FailureCodePermissionInterrupted {
		return s.store.resolveInterruptedPermission(ctx, in)
	}
	return api.PermissionResolution{}, err
}
