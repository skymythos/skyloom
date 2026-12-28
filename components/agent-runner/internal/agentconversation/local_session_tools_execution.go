package agentconversation

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
)

func (scope *localSessionTools) currentTurn(ctx context.Context, allowPending bool) (api.Turn, error) {
	q := scope.request
	tx, err := scope.store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return api.Turn{}, err
	}
	defer func() { _ = tx.Rollback() }()
	turn, err := scope.store.turn(ctx, tx, q.WorkspaceID, q.ConversationID, q.TurnID)
	if err != nil {
		return turn, err
	}
	if turn.UserID != scope.store.owner || turn.WorkspaceID != q.WorkspaceID || turn.ConversationID != q.ConversationID || turn.Status != "running" {
		return turn, ErrForbidden
	}
	var pending int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM user_questions WHERE workspace=? AND conversation=? AND turn=? AND state='pending'`, q.WorkspaceID, q.ConversationID, q.TurnID).Scan(&pending); err != nil {
		return turn, err
	}
	if pending != 0 && !allowPending {
		return turn, ErrConflict
	}
	return turn, tx.Commit()
}

func (scope *localSessionTools) authorizedTurn(ctx context.Context, name string) (api.Turn, error) {
	if scope.questionInFlight.Load() {
		return api.Turn{}, ErrConflict
	}
	if _, err := scope.currentTurn(ctx, false); err != nil {
		return api.Turn{}, err
	}
	if err := authorizeSessionTool(ctx, scope.authorization, name); err != nil {
		return api.Turn{}, err
	}
	if scope.questionInFlight.Load() {
		return api.Turn{}, ErrConflict
	}
	return scope.currentTurn(ctx, false)
}

func (scope *localSessionTools) execute(ctx context.Context, name string, raw json.RawMessage, sourceID string) (json.RawMessage, error) {
	turn, err := scope.authorizedTurn(ctx, name)
	if err != nil {
		return nil, err
	}
	if name == sessiontools.SkillReadToolName {
		return scope.readSkill(ctx, turn, raw)
	}
	return scope.present(ctx, raw, sourceID)
}

func (scope *localSessionTools) present(ctx context.Context, raw json.RawMessage, sourceID string) (json.RawMessage, error) {
	callID := sourceID
	var err error
	if callID == "" {
		callID, err = sessionToolID("mcp-call-")
		if err != nil {
			return nil, err
		}
	}
	if err = scope.usage(ctx, native.RuntimeUsageEvent{Kind: native.RuntimeUsageMCPStart, ID: "skymythos-platform", Name: "SkyMythos Platform", CallID: callID}); err != nil {
		return nil, err
	}
	out, ok := sessiontools.ValidatePresentation(raw)
	var executeErr error
	if !ok {
		executeErr = ErrInvalid
	}
	status := "succeeded"
	if executeErr != nil {
		status = "failed"
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		status = "canceled"
	}
	_ = scope.usage(ctx, native.RuntimeUsageEvent{Kind: native.RuntimeUsageMCPEnd, ID: "skymythos-platform", Name: "SkyMythos Platform", CallID: callID, Status: status})
	return out, executeErr
}

func (scope *localSessionTools) readSkill(ctx context.Context, turn api.Turn, raw json.RawMessage) (json.RawMessage, error) {
	var input sessiontools.SkillRead
	if decodeSessionObject(raw, &input) != nil || input.SkillID == "" || input.Offset < 0 {
		return nil, ErrInvalid
	}
	source, err := frozenSessionSkill(turn, input.SkillID)
	if err != nil {
		return nil, err
	}
	out, err := sessiontools.ReadFrozenSkillSource(source, input)
	if err != nil || input.Path == "" {
		return out, err
	}
	if err = scope.usage(ctx, native.RuntimeUsageEvent{Kind: native.RuntimeUsageSkillRead, ID: source.ID, Name: source.Name, Version: source.Version}); err != nil {
		return nil, err
	}
	return out, nil
}

func decodeSessionObject(raw json.RawMessage, value any) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return ErrInvalid
	}
	for _, value := range fields {
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return ErrInvalid
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(value) != nil || decoder.Decode(new(any)) != io.EOF {
		return ErrInvalid
	}
	return nil
}

func frozenSessionSkill(turn api.Turn, skillID string) (api.InstructionSource, error) {
	if turn.Instructions == nil {
		return api.InstructionSource{}, ErrNotFound
	}
	shared := turn.PersonalMemorySnapshotID == "shared-context-v1:no-private-memory"
	for _, source := range turn.Instructions.Sources {
		if source.Kind == "group_context" {
			shared = true
		}
	}
	for _, source := range turn.Instructions.Sources {
		if !source.Enabled || source.ID != skillID || !allowedSessionSkillKind(source.Kind, shared) {
			continue
		}
		return source, nil
	}
	return api.InstructionSource{}, ErrNotFound
}

func allowedSessionSkillKind(kind string, shared bool) bool {
	if kind == "system_skill" {
		return true
	}
	if shared {
		return false
	}
	return kind == "selected_skill" || kind == "installed_skill"
}

func sessionToolID(prefix string) (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(raw[:]), nil
}

func (scope *localSessionTools) usage(ctx context.Context, event native.RuntimeUsageEvent) error {
	id, err := sessionToolID("usage-")
	if err != nil {
		return err
	}
	event.SchemaVersion, event.EventID = 1, id
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	q := scope.request
	return scope.store.AppendPlatformEvent(ctx, q.WorkspaceID, q.ConversationID, q.TurnID, api.Event{Type: api.RuntimeUsageEventType, Data: raw})
}
