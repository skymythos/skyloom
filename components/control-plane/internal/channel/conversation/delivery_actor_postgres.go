package conversation

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// DeliveryActor returns the sender external id frozen on the submitted message
// that produced one Turn.
func (repository *PostgresRepository) DeliveryActor(ctx context.Context, provider, tenantID, conversationID, turnID string) (string, error) {
	var sender string
	err := repository.pool.QueryRow(ctx, `SELECT sender_external_id FROM lark_channel_message_bindings WHERE provider=$1 AND tenant_id=$2 AND conversation_id=$3 AND turn_id=$4 AND state='submitted'`, provider, tenantID, conversationID, turnID).Scan(&sender)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return sender, err
}
