package workspaceagent

import (
	"context"
	"time"
)

func (r *PostgresRepository) ClaimMemoryEvidence(ctx context.Context, owner string, limit uint, lease time.Duration, now time.Time) ([]MemoryEvidenceDelivery, error) {
	rows, err := r.pool.Query(ctx, `WITH candidates AS (
SELECT id FROM workspace_agent_memory_evidence_outbox
WHERE (state='pending' AND available_at <= $1) OR (state='leased' AND lease_until <= $1)
ORDER BY created_at,id FOR UPDATE SKIP LOCKED LIMIT $2
), claimed AS (
UPDATE workspace_agent_memory_evidence_outbox o SET state='leased',lease_owner=$3,lease_until=$4,updated_at=$1
FROM candidates c WHERE o.id=c.id
RETURNING o.id,o.turn_id,o.user_id::text,o.conversation_id,o.attempts,o.created_at
) SELECT o.id,o.turn_id,o.user_id,o.conversation_id,o.attempts,o.created_at,c.workspace_id,'' FROM claimed o JOIN workspace_chat_conversations c ON c.id=o.conversation_id`, now, limit, owner, now.Add(lease))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []MemoryEvidenceDelivery{}
	for rows.Next() {
		var value MemoryEvidenceDelivery
		if err = rows.Scan(&value.ID, &value.TurnID, &value.UserID, &value.ConversationID, &value.Attempts, &value.CreatedAt, &value.WorkspaceID, &value.ProjectID); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) CompleteMemoryEvidence(ctx context.Context, id, owner string, now time.Time) error {
	tag, err := r.pool.Exec(ctx, "UPDATE workspace_agent_memory_evidence_outbox SET state='succeeded',lease_owner=NULL,lease_until=NULL,last_error=NULL,updated_at=$3 WHERE id=$1 AND state='leased' AND lease_owner=$2", id, owner, now)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return err
}

func (r *PostgresRepository) RetryMemoryEvidence(ctx context.Context, id, owner, message string, availableAt time.Time, dead bool) error {
	state := "pending"
	if dead {
		state = "dead"
	}
	tag, err := r.pool.Exec(ctx, "UPDATE workspace_agent_memory_evidence_outbox SET state=$3,attempts=attempts+1,available_at=$4,lease_owner=NULL,lease_until=NULL,last_error=$5,updated_at=$4 WHERE id=$1 AND state='leased' AND lease_owner=$2", id, owner, state, availableAt, boundedEvidenceText(message, 2000))
	if err == nil && tag.RowsAffected() == 0 {
		return ErrConflict
	}
	return err
}
