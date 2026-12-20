package workspaceagent

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// HostedLearningReference contains identifiers only. The consumer reopens the
// authoritative Conversation under the current Principal before learning.
type HostedLearningReference struct {
	TurnID         string
	ConversationID string
	WorkspaceID    string
	UserID         string
	LeaseToken     string
	Attempts       int
}

// ListHostedLearningHistory is keyset-paged over terminal references. It is
// separate from the public conversation list, whose 100-row limit is for UI.
func (r *PostgresRepository) ListHostedLearningHistory(ctx context.Context, userID, workspaceID, afterConversationID, afterTurnID string, limit int) ([]HostedLearningReference, error) {
	if r == nil || r.pool == nil || userID == "" || workspaceID == "" || limit < 1 || limit > 102 {
		return nil, ErrInvalid
	}
	rows, err := r.pool.Query(ctx, `SELECT r.turn_id,r.conversation_id,r.workspace_id,r.user_id::text
FROM workspace_agent_hosted_learning_refs r
JOIN workspace_chat_conversations c ON c.id=r.conversation_id
WHERE r.user_id=$1 AND r.workspace_id=$2 AND c.deleted_at IS NULL
  AND (r.conversation_id,r.turn_id)>=($3,$4)
ORDER BY r.conversation_id,r.turn_id LIMIT $5`, userID, workspaceID, afterConversationID, afterTurnID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	refs := []HostedLearningReference{}
	for rows.Next() {
		var ref HostedLearningReference
		if err = rows.Scan(&ref.TurnID, &ref.ConversationID, &ref.WorkspaceID, &ref.UserID); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}

func (r *PostgresRepository) ClaimHostedLearning(ctx context.Context, limit int, lease time.Duration) ([]HostedLearningReference, error) {
	if r == nil || r.pool == nil || limit < 1 || limit > 100 || lease < time.Minute || lease > time.Hour {
		return nil, ErrInvalid
	}
	token := uuid.NewString()
	rows, err := r.pool.Query(ctx, `WITH candidates AS (
SELECT turn_id FROM workspace_agent_hosted_learning_refs
WHERE (state='pending' AND available_at<=clock_timestamp()) OR (state='leased' AND lease_until<=clock_timestamp())
ORDER BY available_at,turn_id FOR UPDATE SKIP LOCKED LIMIT $1
), claimed AS (
UPDATE workspace_agent_hosted_learning_refs r
SET state='leased',lease_token=$2,lease_until=clock_timestamp()+($3::bigint * interval '1 microsecond'),updated_at=clock_timestamp()
FROM candidates c WHERE r.turn_id=c.turn_id
RETURNING r.turn_id,r.conversation_id,r.workspace_id,r.user_id::text,r.lease_token,r.attempts
) SELECT turn_id,conversation_id,workspace_id,user_id,lease_token,attempts FROM claimed`, limit, token, lease.Microseconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	refs := []HostedLearningReference{}
	for rows.Next() {
		var ref HostedLearningReference
		if err = rows.Scan(&ref.TurnID, &ref.ConversationID, &ref.WorkspaceID, &ref.UserID, &ref.LeaseToken, &ref.Attempts); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}

func (r *PostgresRepository) CompleteHostedLearning(ctx context.Context, ref HostedLearningReference) error {
	if r == nil || r.pool == nil || ref.TurnID == "" || ref.LeaseToken == "" {
		return ErrInvalid
	}
	tag, err := r.pool.Exec(ctx, `UPDATE workspace_agent_hosted_learning_refs
SET state='succeeded',lease_token=NULL,lease_until=NULL,updated_at=clock_timestamp()
WHERE turn_id=$1 AND state='leased' AND lease_token=$2`, ref.TurnID, ref.LeaseToken)
	if err == nil && tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return err
}

func (r *PostgresRepository) RetryHostedLearning(ctx context.Context, ref HostedLearningReference, delay time.Duration) error {
	if r == nil || r.pool == nil || ref.TurnID == "" || ref.LeaseToken == "" || delay < 0 || delay > 24*time.Hour {
		return ErrInvalid
	}
	tag, err := r.pool.Exec(ctx, `UPDATE workspace_agent_hosted_learning_refs
SET state='pending',attempts=attempts+1,available_at=clock_timestamp()+($3::bigint * interval '1 microsecond'),lease_token=NULL,lease_until=NULL,updated_at=clock_timestamp()
WHERE turn_id=$1 AND state='leased' AND lease_token=$2`, ref.TurnID, ref.LeaseToken, delay.Microseconds())
	if err == nil && tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return err
}
