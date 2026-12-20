package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation/convtitle"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

func (s *Store) DirectDispatch(ctx context.Context, ws, conv, key string, d api.DirectDispatch) (api.DirectDispatchReceipt, error) {
	if !validID(ws) || !validID(conv) || !validID(d.SessionID) || !validID(d.AgentAssetID) || !validID(d.MessageID) || !validID(d.TurnID) || key == "" || len(key) > 200 || strings.TrimSpace(d.ReleaseVersion) == "" || strings.TrimSpace(d.Instruction) == "" || len(d.Instruction) > 16000 || len(d.RequestSHA256) != 64 {
		return api.DirectDispatchReceipt{}, ErrInvalid
	}
	if d.ActionMode != "" && d.ActionMode != "automatic" && d.ActionMode != "smart_approval" && d.ActionMode != "confirm_each" {
		return api.DirectDispatchReceipt{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return api.DirectDispatchReceipt{}, err
	}
	defer tx.Rollback()
	c, err := s.conversation(ctx, tx, ws, conv)
	if err != nil {
		return api.DirectDispatchReceipt{}, err
	}
	if !d.ReadOnly {
		if err = s.writableThread(ctx, tx, ws, conv); err != nil {
			return api.DirectDispatchReceipt{}, err
		}
	}
	var priorDigest string
	var prior []byte
	err = tx.QueryRowContext(ctx, `SELECT digest,response FROM commands WHERE workspace=? AND key=?`, ws, key).Scan(&priorDigest, &prior)
	if err == nil {
		if priorDigest != d.RequestSHA256 {
			return api.DirectDispatchReceipt{}, ErrConflict
		}
		var out api.DirectDispatchReceipt
		if json.Unmarshal(prior, &out) != nil {
			return out, ErrInvalid
		}
		return out, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return api.DirectDispatchReceipt{}, err
	}
	if d.ReadOnly {
		return api.DirectDispatchReceipt{}, ErrNotFound
	}
	if err = s.resetThreadReview(ctx, tx, c); err != nil {
		return api.DirectDispatchReceipt{}, err
	}
	d.Instructions, err = s.freezeThreadInstructions(ctx, tx, c, d.Instructions)
	if err != nil {
		return api.DirectDispatchReceipt{}, err
	}
	var memberRaw []byte
	if err = tx.QueryRowContext(ctx, `SELECT document FROM collaboration WHERE id=? AND conversation=? AND kind='member'`, d.SessionID, conv).Scan(&memberRaw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return api.DirectDispatchReceipt{}, ErrNotFound
		}
		return api.DirectDispatchReceipt{}, err
	}
	var member struct {
		WorkspaceID string                                   `json:"workspaceId"`
		UserID      string                                   `json:"userId"`
		Status      string                                   `json:"status"`
		Agent       struct{ AssetID, ReleaseVersion string } `json:"agent"`
	}
	if json.Unmarshal(memberRaw, &member) != nil {
		return api.DirectDispatchReceipt{}, ErrInvalid
	}
	if member.WorkspaceID != ws || member.UserID != s.owner {
		return api.DirectDispatchReceipt{}, ErrForbidden
	}
	if member.Agent.AssetID != d.AgentAssetID || member.Agent.ReleaseVersion != d.ReleaseVersion || member.Status == "left" {
		return api.DirectDispatchReceipt{}, ErrConflict
	}
	if member.Status == "working" || member.Status == "input_required" {
		return api.DirectDispatchReceipt{}, ErrActive
	}
	blocked, err := directDispatchBlocked(ctx, tx, conv, d.SessionID)
	if err != nil {
		return api.DirectDispatchReceipt{}, err
	}
	if blocked {
		return api.DirectDispatchReceipt{}, ErrActive
	}
	now := time.Now().UTC()
	if err = convtitle.MaybeSetFirstDirectMessage(ctx, tx, conv, &c, d.Instruction, d.DisplayName); err != nil {
		return api.DirectDispatchReceipt{}, err
	}
	if d.ActionMode != "" && c.ActionMode != d.ActionMode {
		c.ActionMode = d.ActionMode
		c.ActionModeRevision++
	}
	attribution := &api.MessageAgent{Kind: "role_agent", AgentAssetID: d.AgentAssetID, SessionID: d.SessionID, DisplayName: strings.TrimSpace(d.DisplayName)}
	m := api.Message{ID: d.MessageID, ConversationID: conv, TurnID: d.TurnID, Role: "user", Text: strings.TrimSpace(d.Instruction), Action: "role_agent_dispatch", Recipient: attribution, CreatedAt: now}
	t := api.Turn{WorkRootID: d.WorkRootID, ID: d.TurnID, ConversationID: conv, WorkspaceID: ws, UserID: s.owner, MessageID: m.ID, Text: m.Text, Instructions: d.Instructions, Status: "running", Revision: 1, NextEventSequence: 2, RequestSHA256: d.RequestSHA256, CreatedAt: now, UpdatedAt: now}
	var turnOrdinal, messageOrdinal int64
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(ordinal),0)+1 FROM turns WHERE conversation=?`, conv).Scan(&turnOrdinal); err != nil {
		return api.DirectDispatchReceipt{}, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(ordinal),0)+2 FROM messages WHERE conversation=?`, conv).Scan(&messageOrdinal); err != nil {
		return api.DirectDispatchReceipt{}, err
	}
	m.Ordinal = messageOrdinal
	if _, err = tx.ExecContext(ctx, `INSERT INTO turns(id,conversation,document,status,ordinal) VALUES(?,?,?,?,?)`, t.ID, conv, encode(t), t.Status, turnOrdinal); err != nil {
		return api.DirectDispatchReceipt{}, ErrConflict
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO messages(id,conversation,document,ordinal) VALUES(?,?,?,?)`, m.ID, conv, encode(m), messageOrdinal); err != nil {
		return api.DirectDispatchReceipt{}, ErrConflict
	}
	e := api.Event{TurnID: t.ID, Sequence: 1, Type: "turn.accepted", Data: encode(map[string]any{"status": "running", "recipient": attribution, "actionMode": c.ActionMode, "message": m, "messageId": t.MessageID, "revision": t.Revision}), OccurredAt: now}
	e, err = appendEvent(ctx, tx, conv, e)
	if err != nil {
		return api.DirectDispatchReceipt{}, err
	}
	if c.ProjectID != "" && c.ThreadID == "" {
		if err = s.renameThread(ctx, tx, c); err != nil {
			return api.DirectDispatchReceipt{}, err
		}
	}
	c.UpdatedAt = now
	if _, err = tx.ExecContext(ctx, `UPDATE conversations SET document=? WHERE id=?`, encode(c), conv); err != nil {
		return api.DirectDispatchReceipt{}, err
	}
	acceptance := api.DirectDispatchAcceptance{Message: m, Turn: t, Events: []api.Event{e}}
	stored := api.DirectDispatchReceipt{Acceptance: acceptance}
	if _, err = tx.ExecContext(ctx, `INSERT INTO commands(workspace,key,digest,response) VALUES(?,?,?,?)`, ws, key, d.RequestSHA256, encode(stored)); err != nil {
		return api.DirectDispatchReceipt{}, ErrConflict
	}
	out := api.DirectDispatchReceipt{Acceptance: acceptance, Fresh: true}
	return out, tx.Commit()
}

// directDispatchBlocked 只放行归属于其他成员的活动角色 Turn。缺失或损坏的来源消息
// 无法证明归属，因而与主 Agent 的 queued/running Turn 一样保持排他。
func directDispatchBlocked(ctx context.Context, tx *sql.Tx, conv, member string) (bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT t.id,t.document,m.document FROM turns t
		LEFT JOIN messages m ON m.id=CASE WHEN json_valid(t.document) THEN json_extract(t.document,'$.messageId') END
			AND m.conversation=t.conversation
		WHERE t.conversation=? AND t.status IN ('queued','running')`, conv)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var turnRaw []byte
		var messageRaw []byte
		if err := rows.Scan(&id, &turnRaw, &messageRaw); err != nil {
			return false, err
		}
		var turn api.Turn
		var source api.Message
		if json.Unmarshal(turnRaw, &turn) != nil || json.Unmarshal(messageRaw, &source) != nil ||
			turn.ID != id || turn.ConversationID != conv || source.ID != turn.MessageID || source.TurnID != id ||
			source.ConversationID != conv || source.Role != "user" || source.Action != "role_agent_dispatch" ||
			source.Recipient == nil || source.Recipient.Kind != "role_agent" ||
			!validID(source.Recipient.SessionID) || !validID(source.Recipient.AgentAssetID) ||
			source.Recipient.SessionID == member {
			return true, nil
		}
	}
	return false, rows.Err()
}

type memberDocument struct {
	ID, ConversationID, WorkspaceID, UserID, Status, RecommendationID string
	Revision                                                          uint64
	LastInvocationID, LastInvocationTurnID                            string
	InvocationTurnID                                                  string `json:"_invocationTurnId"`
}

func parseMember(b []byte) (memberDocument, error) {
	var d memberDocument
	if json.Unmarshal(b, &d) != nil || !validID(d.ID) || !validID(d.ConversationID) {
		return d, ErrInvalid
	}
	return d, nil
}
func (s *Store) readMember(ctx context.Context, tx *sql.Tx, kind, id string) (json.RawMessage, memberDocument, error) {
	var b []byte
	err := tx.QueryRowContext(ctx, `SELECT document FROM collaboration WHERE id=? AND kind=?`, id, kind).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, memberDocument{}, ErrNotFound
	}
	if err != nil {
		return nil, memberDocument{}, err
	}
	d, err := parseMember(b)
	if err != nil {
		return nil, d, err
	}
	if _, err = s.conversation(ctx, tx, d.WorkspaceID, d.ConversationID); err != nil {
		return nil, d, err
	}
	return b, d, nil
}
func (s *Store) writeMember(ctx context.Context, tx *sql.Tx, kind string, b []byte, expected *uint64) error {
	d, err := parseMember(b)
	if err != nil {
		return err
	}
	if d.UserID != "" && d.UserID != s.owner {
		return ErrForbidden
	}
	if err = s.authorizeMemberThread(ctx, tx, kind, d); err != nil {
		return err
	}
	if kind != "event" {
		if _, err = s.conversation(ctx, tx, d.WorkspaceID, d.ConversationID); err != nil {
			return err
		}
	}
	if expected == nil {
		_, err = tx.ExecContext(ctx, `INSERT INTO collaboration(id,conversation,kind,revision,document) VALUES(?,?,?,?,?)`, d.ID, d.ConversationID, kind, d.Revision, b)
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE collaboration SET revision=?,document=? WHERE id=? AND kind=? AND conversation=? AND revision=?`, d.Revision, b, d.ID, kind, d.ConversationID, *expected)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return ErrConflict
	}
	return err
}
func (s *Store) Collaboration(ctx context.Context, ws, conv, operation string, q api.Collaboration) (any, error) {
	if operation == "members.recommend" || operation == "members.decide" || operation == "members.update" {
		var event struct{ ID, ConversationID, ActorUserID string }
		if json.Unmarshal(q.Event, &event) != nil || !validID(event.ID) || event.ConversationID != conv || event.ActorUserID != s.owner {
			return nil, ErrInvalid
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	switch operation {
	case "members.list":
		if _, err = s.conversation(ctx, tx, ws, conv); err != nil {
			return nil, err
		}
		out := map[string][]json.RawMessage{"sessions": {}, "recommendations": {}, "events": {}}
		rows, err := tx.QueryContext(ctx, `SELECT kind,document FROM collaboration WHERE conversation=? ORDER BY COALESCE(json_extract(document,'$.createdAt'),json_extract(document,'$.occurredAt')),id`, conv)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var kind string
			var b []byte
			if err = rows.Scan(&kind, &b); err != nil {
				return nil, err
			}
			key := map[string]string{"member": "sessions", "recommendation": "recommendations", "event": "events"}[kind]
			if key != "" {
				out[key] = append(out[key], b)
			}
		}
		return out, rows.Err()
	case "members.get":
		if q.Kind != "member" && q.Kind != "recommendation" {
			return nil, ErrInvalid
		}
		b, d, err := s.readMember(ctx, tx, q.Kind, q.ID)
		if err != nil {
			return nil, err
		}
		if ws != "" && d.WorkspaceID != ws {
			return nil, ErrForbidden
		}
		return b, nil
	case "members.find":
		var b []byte
		err = tx.QueryRowContext(ctx, `SELECT d.document FROM collaboration d JOIN conversations c ON c.id=d.conversation WHERE c.workspace=? AND c.deleted=0 AND d.kind='recommendation' AND json_extract(d.document,'$._idempotencyKey')=?`, ws, q.Key).Scan(&b)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return json.RawMessage(b), err
	case "members.recommend":
		d, err := parseMember(q.Value)
		if err != nil {
			return nil, err
		}
		if d.WorkspaceID != ws || d.ConversationID != conv || d.UserID != s.owner || d.Status != "pending" || d.Revision != 1 || q.Key == "" {
			return nil, ErrInvalid
		}
		var private struct {
			Key string `json:"_idempotencyKey"`
		}
		if json.Unmarshal(q.Value, &private) != nil || private.Key != q.Key {
			return nil, ErrInvalid
		}
		var old []byte
		err = tx.QueryRowContext(ctx, `SELECT d.document FROM collaboration d JOIN conversations c ON c.id=d.conversation WHERE c.workspace=? AND d.kind='recommendation' AND json_extract(d.document,'$._idempotencyKey')=?`, ws, q.Key).Scan(&old)
		if err == nil {
			return nil, ErrConflict
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if err = s.writeMember(ctx, tx, "recommendation", q.Value, nil); err != nil {
			return nil, err
		}
		if err = s.writeMember(ctx, tx, "event", q.Event, nil); err != nil {
			return nil, err
		}
		return json.RawMessage(q.Value), tx.Commit()
	case "members.decide":
		b, current, err := s.readMember(ctx, tx, "recommendation", q.ID)
		if err != nil {
			return nil, err
		}
		if current.WorkspaceID != ws || current.ConversationID != conv {
			return nil, ErrForbidden
		}
		if current.Revision != q.Revision || current.Status != "pending" || (q.Status != "confirmed" && q.Status != "dismissed") {
			return nil, ErrConflict
		}
		var fields map[string]any
		if json.Unmarshal(b, &fields) != nil {
			return nil, ErrInvalid
		}
		now := time.Now().UTC()
		fields["status"] = q.Status
		fields["revision"] = current.Revision + 1
		fields["updatedAt"] = now
		fields["decidedAt"] = now
		if q.Status == "confirmed" {
			child, err := parseMember(q.Session)
			if err != nil {
				return nil, err
			}
			if child.RecommendationID != current.ID || child.ConversationID != current.ConversationID || child.WorkspaceID != current.WorkspaceID || child.UserID != s.owner {
				return nil, ErrInvalid
			}
			if err = s.writeMember(ctx, tx, "member", q.Session, nil); err != nil {
				return nil, err
			}
		}
		if err = s.writeMember(ctx, tx, "recommendation", encode(fields), &q.Revision); err != nil {
			return nil, err
		}
		if err = s.writeMember(ctx, tx, "event", q.Event, nil); err != nil {
			return nil, err
		}
		return map[string]any{"recommendation": fields, "session": json.RawMessage(q.Session)}, tx.Commit()
	case "members.update":
		old, current, err := s.readMember(ctx, tx, "member", q.ID)
		if err != nil {
			return nil, err
		}
		if current.WorkspaceID != ws || current.ConversationID != conv {
			return nil, ErrForbidden
		}
		next, err := parseMember(q.Value)
		if err != nil {
			return nil, err
		}
		if next.ID != current.ID || next.ConversationID != current.ConversationID || next.WorkspaceID != current.WorkspaceID || next.UserID != current.UserID || next.Revision != q.Revision+1 {
			return nil, ErrInvalid
		}
		var before, after map[string]json.RawMessage
		_ = json.Unmarshal(old, &before)
		_ = json.Unmarshal(q.Value, &after)
		for _, key := range []string{"agent", "executionBinding", "recommendationId"} {
			if digest(before[key]) != digest(after[key]) {
				return nil, ErrConflict
			}
		}
		if err = s.writeMember(ctx, tx, "member", q.Value, &q.Revision); err != nil {
			return nil, err
		}
		if err = s.writeMember(ctx, tx, "event", q.Event, nil); err != nil {
			return nil, err
		}
		direct, finalizeErr := s.finalizeDirectDispatch(ctx, tx, q.Value)
		if finalizeErr != nil {
			return nil, finalizeErr
		}
		var source struct {
			LocalTurn string `json:"_invocationTurnId"`
		}
		_ = json.Unmarshal(q.Value, &source)
		var workRoot string
		if source.LocalTurn != "" {
			readErr := tx.QueryRowContext(ctx, `SELECT COALESCE(json_extract(document,'$.workRootId'),'') FROM turns WHERE id=? AND conversation=?`, source.LocalTurn, conv).Scan(&workRoot)
			if readErr != nil && !errors.Is(readErr, sql.ErrNoRows) {
				return nil, readErr
			}
		}
		if !direct || workRoot != "" {
			if err = s.recordCollaborationReceipt(ctx, tx, old, q.Value); err != nil {
				return nil, err
			}
		}
		return q.Value, tx.Commit()
	default:
		return nil, ErrInvalid
	}
}

func (s *Store) finalizeDirectDispatch(ctx context.Context, tx *sql.Tx, memberRaw []byte) (bool, error) {
	var member struct {
		ID, ConversationID, Status, LastOutput, LastFailureCode, ExecutionID string
		LastContent                                                          []contentv1.Part                      `json:"lastContent"`
		TurnID                                                               string                                `json:"_invocationTurnId"`
		Agent                                                                struct{ AssetID, DisplayName string } `json:"agent"`
	}
	if json.Unmarshal(memberRaw, &member) != nil || member.TurnID == "" {
		return false, nil
	}
	var turnRaw, messageRaw []byte
	err := tx.QueryRowContext(ctx, `SELECT t.document,m.document FROM turns t JOIN messages m ON m.id=json_extract(t.document,'$.messageId') WHERE t.id=? AND t.conversation=?`, member.TurnID, member.ConversationID).Scan(&turnRaw, &messageRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var t api.Turn
	var source api.Message
	if json.Unmarshal(turnRaw, &t) != nil || json.Unmarshal(messageRaw, &source) != nil || source.Action != "role_agent_dispatch" {
		return false, nil
	}
	// 子成员复用根 Turn 仅表示来源，不拥有原人类消息的主角色回复。
	if source.Recipient == nil || source.Recipient.SessionID != member.ID {
		return false, nil
	}
	if t.Status != "running" {
		return true, nil
	}
	if member.Status == "working" {
		return true, nil
	}
	now := time.Now().UTC()
	t.Status = "succeeded"
	eventType := "turn.succeeded"
	if member.Status == "failed" {
		t.Status, t.FailureCode, eventType = "failed", member.LastFailureCode, "turn.failed"
		if t.FailureCode == "" {
			t.FailureCode = "role_agent_invocation_failed"
		}
	}
	if member.Status != "ready" && member.Status != "failed" {
		return true, nil
	}
	t.Revision++
	t.UpdatedAt, t.CompletedAt = now, &now
	text := strings.TrimSpace(member.LastOutput)
	if text == "" && t.Status == "failed" {
		text = "成员执行失败，请查看执行记录后重试。"
	}
	sender := &api.MessageAgent{Kind: "role_agent", AgentAssetID: member.Agent.AssetID, SessionID: member.ID, DisplayName: member.Agent.DisplayName}
	reply := api.Message{ID: t.ID + "-reply", ConversationID: t.ConversationID, TurnID: t.ID, Role: "assistant", Text: text, Action: "role_agent_result", Sender: sender, CreatedAt: now, DeliveredAt: &now}
	reply.Content = textContent(text)
	if t.Status == "succeeded" {
		if member.LastContent != nil {
			reply.Content = chatcontent.Clone(member.LastContent)
			reply.Text = chatcontent.Text(reply.Content)
		} else {
			last, readErr := lastNativeSequence(ctx, tx, t.ConversationID, t.ID)
			if readErr != nil {
				return true, readErr
			}
			segment, readErr := inputSegment(ctx, tx, t.ConversationID, t.ID, last+1)
			if readErr != nil {
				return true, readErr
			}
			reply.Content = replaceMessageText(segment.content, text)
		}
	}
	var ordinal int64
	if err = tx.QueryRowContext(ctx, `SELECT ordinal FROM messages WHERE id=?`, t.MessageID).Scan(&ordinal); err != nil {
		return true, err
	}
	if err = writeMessageUpdate(ctx, tx, &t, reply, ordinal+1, now); err != nil {
		return true, err
	}
	e := api.Event{TurnID: t.ID, Sequence: t.NextEventSequence, Type: eventType, Data: encode(map[string]any{"status": t.Status, "failureCode": t.FailureCode, "sender": sender}), OccurredAt: now}
	if _, err = appendEvent(ctx, tx, t.ConversationID, e); err != nil {
		return true, err
	}
	t.NextEventSequence++
	if _, err = tx.ExecContext(ctx, `UPDATE turns SET document=?,status=? WHERE id=?`, encode(t), t.Status, t.ID); err != nil {
		return true, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE conversations SET document=json_set(document,'$.updatedAt',?) WHERE id=?`, now.Format(time.RFC3339Nano), t.ConversationID); err != nil {
		return true, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE commands SET response=json_set(response,'$.status',?,'$.text',?,'$.content',json(?),'$.executionId',?) WHERE json_extract(response,'$.acceptance.turn.id')=?`, member.Status, reply.Text, string(encode(reply.Content)), member.ExecutionID, t.ID); err != nil {
		return true, err
	}
	return true, nil
}
