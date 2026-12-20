package agentconversation

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (s *Store) Proposal(ctx context.Context, q api.Request) (any, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if q.Operation == "proposal.create" {
		d, e := parseMember(q.Value)
		if e != nil {
			return nil, e
		}
		if d.UserID != s.owner || d.WorkspaceID != q.WorkspaceID || d.ConversationID != q.ConversationID || d.Status != "pending" || d.Revision != 1 {
			return nil, ErrInvalid
		}
		if err = s.writeMember(ctx, tx, "proposal", q.Value, nil); err != nil {
			return nil, err
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(q.Value, &fields); err != nil {
			return nil, ErrInvalid
		}
		var turnID string
		if err := json.Unmarshal(fields["turnId"], &turnID); err != nil {
			return nil, ErrInvalid
		}
		t, e := s.turn(ctx, tx, d.WorkspaceID, d.ConversationID, turnID)
		if e != nil {
			return nil, e
		}
		if t.Status != "running" {
			return nil, ErrConflict
		}
		event := api.Event{TurnID: turnID, Sequence: t.NextEventSequence, Type: "proposal.created", Data: encode(map[string]any{"proposalId": d.ID, "status": "pending", "revision": 1}), OccurredAt: time.Now().UTC()}
		t.NextEventSequence++
		t.Revision++
		if _, e = appendEvent(ctx, tx, d.ConversationID, event); e != nil {
			return nil, e
		}
		if _, e = tx.ExecContext(ctx, `UPDATE turns SET document=? WHERE id=?`, encode(t), turnID); e != nil {
			return nil, e
		}
		return q.Value, tx.Commit()
	}
	b, current, err := s.readMember(ctx, tx, "proposal", q.TurnID)
	if err != nil {
		return nil, err
	}
	if q.WorkspaceID != "" && q.WorkspaceID != current.WorkspaceID {
		return nil, ErrForbidden
	}
	if q.Operation == "proposal.get" {
		return b, nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(b, &fields) != nil {
		return nil, ErrInvalid
	}
	var oldKey string
	if rawKey, ok := fields["_decisionKey"]; ok {
		if err := json.Unmarshal(rawKey, &oldKey); err != nil {
			slog.Warn("解析提案幂等键失败", "error", err)
		}
	}
	if q.IdempotencyKey == "" {
		return nil, ErrInvalid
	}
	var fresh bool
	switch q.Operation {
	case "proposal.decide":
		if q.Status != "approve" && q.Status != "reject" {
			return nil, ErrInvalid
		}
		if oldKey == q.IdempotencyKey {
			var decision string
			if err := json.Unmarshal(fields["decision"], &decision); err != nil || decision != q.Status {
				return nil, ErrConflict
			}
			return map[string]any{"proposal": fields, "fresh": false}, nil
		}
		if current.Status != "pending" || current.Revision != q.ExpectedRevision {
			return nil, ErrConflict
		}
		state := "approved"
		if q.Status == "reject" {
			state = "rejected"
		}
		fields["status"] = encode(state)
		fields["decision"] = encode(q.Status)
		fields["_decisionKey"] = encode(q.IdempotencyKey)
		fields["decidedAt"] = encode(time.Now().UTC())
		fresh = true
	case "proposal.complete":
		if oldKey != q.IdempotencyKey {
			return nil, ErrConflict
		}
		if current.Status == "applied" {
			return b, nil
		}
		if current.Status != "approved" {
			return nil, ErrConflict
		}
		if !json.Valid(q.Value) {
			return nil, ErrInvalid
		}
		fields["status"] = encode("applied")
		fields["result"] = q.Value
		fields["appliedAt"] = encode(time.Now().UTC())
	default:
		return nil, ErrInvalid
	}
	fields["revision"] = encode(current.Revision + 1)
	fields["updatedAt"] = encode(time.Now().UTC())
	out := encode(fields)
	if err = s.writeMember(ctx, tx, "proposal", out, &current.Revision); err != nil {
		return nil, err
	}
	// Proposal changes appear in the owning turn's local event stream.
	var turnID string
	_ = json.Unmarshal(fields["turnId"], &turnID)
	if turnID != "" {
		t, e := s.turn(ctx, tx, current.WorkspaceID, current.ConversationID, turnID)
		if e != nil {
			return nil, e
		}
		eType := "proposal.applied"
		if q.Operation == "proposal.decide" {
			eType = "proposal.approved"
			if q.Status == "reject" {
				eType = "proposal.rejected"
			}
		}
		event := api.Event{TurnID: turnID, Sequence: t.NextEventSequence, Type: eType, Data: out, OccurredAt: time.Now().UTC()}
		t.NextEventSequence++
		t.Revision++
		if _, e = appendEvent(ctx, tx, current.ConversationID, event); e != nil {
			return nil, e
		}
		if _, e = tx.ExecContext(ctx, `UPDATE turns SET document=? WHERE id=?`, encode(t), turnID); e != nil {
			return nil, e
		}
	}
	if q.Operation == "proposal.decide" {
		return map[string]any{"proposal": fields, "fresh": fresh}, tx.Commit()
	}
	return json.RawMessage(out), tx.Commit()
}
