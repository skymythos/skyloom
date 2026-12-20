package conversation

import (
	"context"
	"encoding/json"
	"time"
)

func (r *PostgresRepository) FindCardTarget(ctx context.Context, event CardActionEvent) (CardTarget, error) {
	var t CardTarget
	var raw []byte
	err := r.pool.QueryRow(ctx, `SELECT mb.provider,mb.tenant_id,mb.external_chat_id,mb.external_thread_id,mb.conversation_id,mb.turn_id,mb.user_id,mb.workspace_id,mb.agent_bot_id,mb.sender_external_id,outbox.payload
FROM lark_channel_progress_cards card JOIN lark_channel_message_bindings mb ON mb.provider=card.provider AND mb.tenant_id=card.tenant_id AND mb.turn_id=card.turn_id
JOIN lark_channel_thread_bindings tb ON tb.provider=mb.provider AND tb.tenant_id=mb.tenant_id AND tb.external_chat_id=mb.external_chat_id AND tb.external_thread_id=mb.external_thread_id AND tb.conversation_id=mb.conversation_id
JOIN lark_channel_outbox outbox ON outbox.dedupe_key='progress:'||card.provider||':'||card.tenant_id||':'||card.turn_id
WHERE card.provider=$1 AND card.tenant_id=$2 AND card.card_message_id=$3 AND mb.external_chat_id=$4 AND mb.turn_id=$5 AND mb.state='submitted'`, event.Provider, event.TenantID, event.ExternalMessageID, event.ExternalChatID, event.Action.TurnID).Scan(&t.Locator.Provider, &t.Locator.TenantID, &t.Locator.ExternalChatID, &t.Locator.ExternalThreadID, &t.ConversationID, &t.TurnID, &t.UserID, &t.WorkspaceID, &t.AgentBotID, &t.SenderExternalID, &raw)
	if err != nil {
		return t, normalizeNotFound(err)
	}
	var payload outboxPayload
	if json.Unmarshal(raw, &payload) != nil || payload.Card == nil {
		return t, ErrInvalid
	}
	t.Card = payload.Card
	return t, nil
}

func (r *PostgresRepository) EnqueueCardAction(ctx context.Context, job CardActionJob, digest string, now time.Time) error {
	raw, err := json.Marshal(job.Event)
	if err != nil {
		return ErrInvalid
	}
	var existing string
	err = r.pool.QueryRow(ctx, `INSERT INTO lark_channel_card_actions(id,payload,digest,state,available_at,created_at,updated_at,provider,tenant_id,actor_user_id) VALUES($1,$2,$3,'queued',$4,$4,$4,$5,$6,$7)
ON CONFLICT(id) DO UPDATE SET id=EXCLUDED.id RETURNING digest`, job.ID, raw, digest, now, job.Event.Provider, job.Event.TenantID, job.ActorUserID).Scan(&existing)
	if err != nil {
		return err
	}
	if existing != digest {
		return ErrIdempotencyConflict
	}
	return nil
}

func (r *PostgresRepository) ClaimCardActions(ctx context.Context, provider, tenantID string, now time.Time, limit int) ([]CardActionJob, error) {
	if limit <= 0 {
		return nil, ErrInvalid
	}
	token := newLeaseToken("card-actions", "worker", now)
	rows, err := r.pool.Query(ctx, `WITH candidates AS (SELECT id FROM lark_channel_card_actions WHERE provider=$4 AND tenant_id=$5 AND ((state='queued' AND available_at<=$1) OR (state='running' AND lease_until<=$1)) ORDER BY available_at,id FOR UPDATE SKIP LOCKED LIMIT $2)
UPDATE lark_channel_card_actions action SET state='running',attempts=attempts+1,lease_token=$3,lease_until=$1::timestamptz+interval '1 minute',updated_at=$1 FROM candidates WHERE action.id=candidates.id RETURNING action.id,action.payload,action.attempts,action.lease_token,action.actor_user_id`, now, limit, token, provider, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := []CardActionJob{}
	for rows.Next() {
		var job CardActionJob
		var raw []byte
		if err = rows.Scan(&job.ID, &raw, &job.Attempts, &job.LeaseToken, &job.ActorUserID); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &job.Event); err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

func (r *PostgresRepository) FinishCardAction(ctx context.Context, job CardActionJob, state string, now time.Time) error {
	if state != "completed" && state != "rejected" && state != "retry" {
		return ErrInvalid
	}
	if state == "retry" {
		state = "queued"
	}
	result, err := r.pool.Exec(ctx, `UPDATE lark_channel_card_actions SET state=$3,lease_token='',lease_until=NULL,available_at=$4::timestamptz+interval '3 seconds',updated_at=$4 WHERE id=$1 AND state='running' AND lease_token=$2`, job.ID, job.LeaseToken, state, now)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}
