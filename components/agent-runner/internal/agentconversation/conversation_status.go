package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

const listConversationsSQL = `SELECT c.document,(SELECT count(*) FROM turns t WHERE t.conversation=c.id AND t.status='running'),(SELECT count(*) FROM turns t WHERE t.conversation=c.id AND t.status='queued'),COALESCE((SELECT t.status FROM turns t WHERE t.conversation=c.id ORDER BY t.ordinal DESC, t.id DESC LIMIT 1),''),(EXISTS(SELECT 1 FROM user_questions uq WHERE uq.conversation=c.id AND uq.state='pending') OR EXISTS(SELECT 1 FROM collaboration cb WHERE cb.conversation=c.id AND cb.kind='member' AND json_extract(cb.document,'$.status')='input_required')),(EXISTS(SELECT 1 FROM collaboration cb WHERE cb.conversation=c.id AND cb.kind IN ('proposal','recommendation') AND json_extract(cb.document,'$.status')='pending') OR EXISTS(SELECT 1 FROM permission_requests pr WHERE pr.conversation=c.id AND pr.state='pending')),EXISTS(SELECT 1 FROM collaboration cb WHERE cb.conversation=c.id AND cb.kind='member' AND json_extract(cb.document,'$.status')='working'),COALESCE((SELECT CAST(json_extract(m.document,'$.text') AS TEXT) FROM messages m WHERE m.conversation=c.id AND COALESCE(trim(CAST(json_extract(m.document,'$.text') AS TEXT)),'')<>'' ORDER BY m.ordinal DESC LIMIT 1),'') FROM conversations c WHERE c.workspace=? AND c.deleted=0 ORDER BY json_extract(c.document,'$.updatedAt') DESC,c.id`

func scanConversationListRows(rows *sql.Rows) ([]api.Conversation, error) {
	out := []api.Conversation{}
	for rows.Next() {
		var b []byte
		var c api.Conversation
		var proj conversationStatusProjection
		var waiting, approval, working int
		var preview string
		if err := rows.Scan(&b, &proj.running, &proj.queued, &proj.lastTurnStatus, &waiting, &approval, &working, &preview); err != nil {
			return nil, err
		}
		if json.Unmarshal(b, &c) != nil {
			return nil, ErrInvalid
		}
		proj.waitingInput = waiting > 0
		proj.awaitingApproval = approval > 0
		proj.memberWorking = working > 0
		proj.apply(&c)
		c.LastMessagePreview = trimConversationPreview(preview)
		out = append(out, c)
	}
	return out, rows.Err()
}

type conversationStatusProjection struct {
	running          int
	queued           int
	lastTurnStatus   string
	waitingInput     bool
	awaitingApproval bool
	memberWorking    bool
}

func (p conversationStatusProjection) apply(conv *api.Conversation) {
	if conv == nil {
		return
	}
	conv.RunningTurnCount = p.running + p.queued
	conv.LastTurnStatus = strings.TrimSpace(p.lastTurnStatus)
	conv.ExecutionState = deriveConversationExecutionState(
		p.running,
		p.queued,
		p.waitingInput,
		p.awaitingApproval,
		p.memberWorking,
		conv.LastTurnStatus,
	)
}

func deriveConversationExecutionState(
	runningCount, queuedCount int,
	waitingInput, awaitingApproval, memberWorking bool,
	lastTurnStatus string,
) string {
	switch {
	case waitingInput:
		return "waiting_input"
	case awaitingApproval:
		return "awaiting_approval"
	case runningCount > 0 || memberWorking:
		return "running"
	case queuedCount > 0:
		return "queued"
	case lastTurnStatus == "failed":
		return "failed"
	case lastTurnStatus == "canceled" || lastTurnStatus == "cancelled" || lastTurnStatus == "cancel_requested":
		return "canceled"
	default:
		return ""
	}
}

func clearDerivedConversationFields(conv *api.Conversation) {
	if conv == nil {
		return
	}
	conv.RunningTurnCount = 0
	conv.LastTurnStatus = ""
	conv.ExecutionState = ""
}

func readConversationStatus(ctx context.Context, q queryer, conversationID string) (conversationStatusProjection, error) {
	var p conversationStatusProjection
	var waiting, approval, working int
	err := q.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM turns t WHERE t.conversation=?1 AND t.status='running'),
		(SELECT count(*) FROM turns t WHERE t.conversation=?1 AND t.status='queued'),
		COALESCE((SELECT t.status FROM turns t WHERE t.conversation=?1 ORDER BY t.ordinal DESC, t.id DESC LIMIT 1),''),
		(EXISTS(SELECT 1 FROM user_questions uq WHERE uq.conversation=?1 AND uq.state='pending')
		 OR EXISTS(SELECT 1 FROM collaboration cb WHERE cb.conversation=?1 AND cb.kind='member' AND json_extract(cb.document,'$.status')='input_required')),
		(EXISTS(SELECT 1 FROM collaboration cb WHERE cb.conversation=?1 AND cb.kind IN ('proposal','recommendation') AND json_extract(cb.document,'$.status')='pending')
		 OR EXISTS(SELECT 1 FROM permission_requests pr WHERE pr.conversation=?1 AND pr.state='pending')),
		EXISTS(SELECT 1 FROM collaboration cb WHERE cb.conversation=?1 AND cb.kind='member' AND json_extract(cb.document,'$.status')='working')`,
		conversationID,
	).Scan(&p.running, &p.queued, &p.lastTurnStatus, &waiting, &approval, &working)
	if err != nil {
		return conversationStatusProjection{}, err
	}
	p.waitingInput = waiting > 0
	p.awaitingApproval = approval > 0
	p.memberWorking = working > 0
	return p, nil
}

func collectDetailProjection(out *api.Detail) conversationStatusProjection {
	var p conversationStatusProjection
	for _, turn := range out.Turns {
		switch turn.Status {
		case "running":
			p.running++
		case "queued":
			p.queued++
		}
		p.lastTurnStatus = turn.Status
	}
	for _, question := range out.Questions {
		if question.State == "pending" {
			p.waitingInput = true
			break
		}
	}
	for _, raw := range out.Proposals {
		var doc struct {
			Status string `json:"status"`
		}
		if json.Unmarshal(raw, &doc) == nil && doc.Status == "pending" {
			p.awaitingApproval = true
			break
		}
	}
	return p
}

func applyLoadedDetailStatus(ctx context.Context, q queryer, out *api.Detail) error {
	if out == nil {
		return nil
	}
	p := collectDetailProjection(out)
	var extraWaiting, extraApproval, extraWorking int
	err := q.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM collaboration cb WHERE cb.conversation=?1 AND cb.kind='member' AND json_extract(cb.document,'$.status')='input_required'),
		(EXISTS(SELECT 1 FROM collaboration cb WHERE cb.conversation=?1 AND cb.kind='recommendation' AND json_extract(cb.document,'$.status')='pending')
		 OR EXISTS(SELECT 1 FROM permission_requests pr WHERE pr.conversation=?1 AND pr.state='pending')),
		EXISTS(SELECT 1 FROM collaboration cb WHERE cb.conversation=?1 AND cb.kind='member' AND json_extract(cb.document,'$.status')='working')`,
		out.Conversation.ID,
	).Scan(&extraWaiting, &extraApproval, &extraWorking)
	if err != nil {
		return err
	}
	p.waitingInput = p.waitingInput || extraWaiting > 0
	p.awaitingApproval = p.awaitingApproval || extraApproval > 0
	p.memberWorking = extraWorking > 0
	p.apply(&out.Conversation)
	return nil
}
