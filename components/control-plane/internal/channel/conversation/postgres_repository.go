package conversation

import (
	"context"
	_ "embed"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_larkchannel.sql
var migrationSQL string

//go:embed migrations/002_retire_routine_outbox.sql
var retireRoutineOutboxSQL string

//go:embed migrations/003_retire_assistant_bindings.sql
var retireAssistantBindingsSQL string

//go:embed migrations/004_retire_run_completion_outbox.sql
var retireRunCompletionOutboxSQL string

//go:embed migrations/005_flow_completed_run_index.sql
var flowCompletedRunIndexSQL string

type PostgresRepository struct {
	pool *pgxpool.Pool
	// tables caches the presence of tables owned by other modules that the
	// progress and Run-completion projections read (see tableExists).
	tables sync.Map
}

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, ErrInvalid
	}
	return &PostgresRepository{pool: pool}, nil
}
func (repository *PostgresRepository) Migrate(ctx context.Context) error {
	for _, statement := range []string{migrationSQL, retireRoutineOutboxSQL, retireAssistantBindingsSQL, retireRunCompletionOutboxSQL, flowCompletedRunIndexSQL} {
		if _, err := repository.pool.Exec(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

func (repository *PostgresRepository) ReceiveEvent(ctx context.Context, value EventReceipt) (EventReceipt, error) {
	_, err := repository.pool.Exec(ctx, `INSERT INTO lark_channel_event_receipts(provider,tenant_id,event_id,payload_sha256,state,failure_code,received_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(provider,tenant_id,event_id) DO NOTHING`, value.Provider, value.TenantID, value.EventID, value.PayloadSHA256, value.State, value.FailureCode, value.ReceivedAt, value.UpdatedAt)
	if err != nil {
		return EventReceipt{}, err
	}
	got, err := scanReceipt(repository.pool.QueryRow(ctx, `SELECT provider,tenant_id,event_id,payload_sha256,state,failure_code,received_at,updated_at FROM lark_channel_event_receipts WHERE provider=$1 AND tenant_id=$2 AND event_id=$3`, value.Provider, value.TenantID, value.EventID))
	if err != nil {
		return EventReceipt{}, err
	}
	if got.PayloadSHA256 != value.PayloadSHA256 {
		return EventReceipt{}, ErrIdempotencyConflict
	}
	return got, nil
}
func (repository *PostgresRepository) SetReceiptState(ctx context.Context, provider, tenant, id string, state ReceiptState, failure string, now time.Time) error {
	tag, err := repository.pool.Exec(ctx, `UPDATE lark_channel_event_receipts SET state=$4,failure_code=$5,updated_at=$6 WHERE provider=$1 AND tenant_id=$2 AND event_id=$3`, provider, tenant, id, state, failure, now)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}
	return nil
}
func (repository *PostgresRepository) GetThreadBinding(ctx context.Context, locator ThreadLocator) (ThreadBinding, error) {
	return scanThread(repository.pool.QueryRow(ctx, `SELECT provider,tenant_id,external_chat_id,external_thread_id,user_id,workspace_id,agent_bot_id,conversation_id,created_at,updated_at FROM lark_channel_thread_bindings WHERE provider=$1 AND tenant_id=$2 AND external_chat_id=$3 AND external_thread_id=$4`, locator.Provider, locator.TenantID, locator.ExternalChatID, locator.ExternalThreadID))
}
func (repository *PostgresRepository) PutThreadBinding(ctx context.Context, value ThreadBinding) error {
	if !value.valid() {
		return ErrInvalid
	}
	_, err := repository.pool.Exec(ctx, `INSERT INTO lark_channel_thread_bindings(provider,tenant_id,external_chat_id,external_thread_id,user_id,workspace_id,agent_bot_id,conversation_id,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT(provider,tenant_id,external_chat_id,external_thread_id) DO UPDATE SET user_id=EXCLUDED.user_id,workspace_id=EXCLUDED.workspace_id,agent_bot_id=EXCLUDED.agent_bot_id,conversation_id=EXCLUDED.conversation_id,updated_at=EXCLUDED.updated_at`, value.Provider, value.TenantID, value.ExternalChatID, value.ExternalThreadID, value.UserID, value.WorkspaceID, value.AgentBotID, value.ConversationID, value.CreatedAt, value.UpdatedAt)
	return err
}

const chatBindingColumns = `provider,tenant_id,external_chat_id,chat_type,user_id,workspace_id,agent_bot_id,enabled,revision,updated_by,created_at,updated_at`

func (repository *PostgresRepository) GetChatBinding(ctx context.Context, provider, tenant, chatID string) (ChatBinding, error) {
	return scanChatBinding(repository.pool.QueryRow(ctx, `SELECT `+chatBindingColumns+` FROM lark_channel_chat_bindings WHERE provider=$1 AND tenant_id=$2 AND external_chat_id=$3`, provider, tenant, chatID))
}

// PutChatBinding writes one binding under optimistic concurrency: the create
// is an insert that refuses an existing row, and the update is guarded by the
// caller's revision. A blind upsert would let the later of two concurrent
// administrative writes silently discard the earlier one.
func (repository *PostgresRepository) PutChatBinding(ctx context.Context, value ChatBinding, expectedRevision uint64) error {
	if !value.valid() {
		return ErrInvalid
	}
	value = value.normalized()
	if expectedRevision == 0 {
		tag, err := repository.pool.Exec(ctx, `INSERT INTO lark_channel_chat_bindings(provider,tenant_id,external_chat_id,chat_type,user_id,workspace_id,agent_bot_id,enabled,revision,updated_by,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,1,$9,$10,$11) ON CONFLICT(provider,tenant_id,external_chat_id) DO NOTHING`,
			value.Provider, value.TenantID, value.ExternalChatID, value.ChatType, value.UserID, value.WorkspaceID, value.AgentBotID, value.Enabled, value.UpdatedBy, value.CreatedAt, value.UpdatedAt)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrConflict
		}
		return nil
	}
	tag, err := repository.pool.Exec(ctx, `UPDATE lark_channel_chat_bindings SET chat_type=$4,user_id=$5,workspace_id=$6,agent_bot_id=$7,enabled=$8,revision=revision+1,updated_by=$9,updated_at=$10
WHERE provider=$1 AND tenant_id=$2 AND external_chat_id=$3 AND revision=$11`,
		value.Provider, value.TenantID, value.ExternalChatID, value.ChatType, value.UserID, value.WorkspaceID, value.AgentBotID, value.Enabled, value.UpdatedBy, value.UpdatedAt, expectedRevision)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return nil
}
func (repository *PostgresRepository) ListChatBindings(ctx context.Context, workspaceID string) ([]ChatBinding, error) {
	rows, err := repository.pool.Query(ctx, `SELECT `+chatBindingColumns+` FROM lark_channel_chat_bindings WHERE workspace_id=$1 ORDER BY created_at,external_chat_id`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []ChatBinding{}
	for rows.Next() {
		value, scanErr := scanChatBinding(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (repository *PostgresRepository) ListKnownSenders(ctx context.Context, workspaceID string) ([]KnownSender, error) {
	rows, err := repository.pool.Query(ctx, `SELECT DISTINCT provider, tenant_id, sender_external_id FROM lark_channel_message_bindings WHERE workspace_id=$1 AND sender_external_id<>'' ORDER BY provider, tenant_id, sender_external_id`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []KnownSender{}
	for rows.Next() {
		var value KnownSender
		if err = rows.Scan(&value.Provider, &value.TenantID, &value.ExternalUserID); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (repository *PostgresRepository) DeleteChatBinding(ctx context.Context, provider, tenant, chatID string) error {
	tag, err := repository.pool.Exec(ctx, `DELETE FROM lark_channel_chat_bindings WHERE provider=$1 AND tenant_id=$2 AND external_chat_id=$3`, provider, tenant, chatID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}
	return nil
}

// ListReplyCandidates returns submitted Turns that reached a terminal status
// and have neither an assistant.reply nor a turn.failed outbox row yet. The
// relay decides the outbox kind from Status; SQL only projects the facts.
// The assistant text is matched by turn_id (populated on Complete and by the
// runtime for streamed text) so two Turns of one thread that finish before a
// relay tick each keep their own reply.
func (repository *PostgresRepository) ListReplyCandidates(ctx context.Context, limit int) ([]ReplyCandidate, error) {
	if limit <= 0 {
		return nil, ErrInvalid
	}
	rows, err := repository.pool.Query(ctx, `SELECT mb.provider,mb.tenant_id,tb.external_chat_id,mb.external_thread_id,mb.conversation_id,mb.turn_id,turn.status,COALESCE(reply.text,''),turn.failure_message,turn.failure_code
FROM lark_channel_message_bindings mb
JOIN lark_channel_thread_bindings tb ON tb.provider=mb.provider AND tb.tenant_id=mb.tenant_id AND tb.external_chat_id=mb.external_chat_id AND tb.external_thread_id=mb.external_thread_id AND tb.conversation_id=mb.conversation_id
JOIN workspace_agent_turns turn ON turn.id=mb.turn_id AND turn.status IN ('succeeded','failed','canceled')
LEFT JOIN LATERAL (SELECT message.text FROM workspace_chat_messages message WHERE message.conversation_id=mb.conversation_id AND message.turn_id=mb.turn_id AND message.role='assistant' ORDER BY message.created_at DESC,message.id DESC LIMIT 1) reply ON true
WHERE mb.state='submitted' AND NOT EXISTS (SELECT 1 FROM lark_channel_outbox outbound WHERE outbound.dedupe_key IN ('assistant-reply:'||mb.provider||':'||mb.tenant_id||':'||mb.turn_id,'turn-failed:'||mb.provider||':'||mb.tenant_id||':'||mb.turn_id))
ORDER BY turn.completed_at,mb.turn_id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []ReplyCandidate{}
	for rows.Next() {
		var value ReplyCandidate
		if err = rows.Scan(&value.Locator.Provider, &value.Locator.TenantID, &value.Locator.ExternalChatID, &value.Locator.ExternalThreadID, &value.ConversationID, &value.TurnID, &value.Status, &value.Text, &value.FailureMessage, &value.FailureCode); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}
func (repository *PostgresRepository) BeginMessage(ctx context.Context, value MessageBinding) (MessageBinding, error) {
	_, err := repository.pool.Exec(ctx, `INSERT INTO lark_channel_message_bindings(provider,tenant_id,external_message_id,event_id,external_chat_id,external_thread_id,sender_external_id,user_id,workspace_id,agent_bot_id,conversation_id,submit_key,turn_id,state,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16) ON CONFLICT(provider,tenant_id,external_message_id) DO NOTHING`, value.Provider, value.TenantID, value.ExternalMessageID, value.EventID, value.ExternalChatID, value.ExternalThreadID, value.SenderExternalID, value.UserID, value.WorkspaceID, value.AgentBotID, value.ConversationID, value.SubmitKey, value.TurnID, value.State, value.CreatedAt, value.UpdatedAt)
	if err != nil {
		return MessageBinding{}, err
	}
	// A retry of a failed submission re-arms the same row (same event and
	// submit key only), so the Workspace Agent port converges on one Turn.
	if _, err = repository.pool.Exec(ctx, `UPDATE lark_channel_message_bindings SET state=$5,updated_at=$6 WHERE provider=$1 AND tenant_id=$2 AND external_message_id=$3 AND event_id=$4 AND submit_key=$7 AND state=$8`, value.Provider, value.TenantID, value.ExternalMessageID, value.EventID, MessagePending, value.UpdatedAt, value.SubmitKey, MessageFailed); err != nil {
		return MessageBinding{}, err
	}
	got, err := scanMessage(repository.pool.QueryRow(ctx, `SELECT `+messageColumns+` FROM lark_channel_message_bindings WHERE provider=$1 AND tenant_id=$2 AND external_message_id=$3`, value.Provider, value.TenantID, value.ExternalMessageID))
	if err != nil {
		return MessageBinding{}, err
	}
	if got.EventID != value.EventID || got.SubmitKey != value.SubmitKey {
		return MessageBinding{}, ErrIdempotencyConflict
	}
	return got, nil
}
func (repository *PostgresRepository) FailMessage(ctx context.Context, provider, tenant, id string, now time.Time) error {
	tag, err := repository.pool.Exec(ctx, `UPDATE lark_channel_message_bindings SET state=$4,updated_at=$5 WHERE provider=$1 AND tenant_id=$2 AND external_message_id=$3 AND state=$6`, provider, tenant, id, MessageFailed, now, MessagePending)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrIdempotencyConflict
	}
	return nil
}
func (repository *PostgresRepository) CompleteMessage(ctx context.Context, provider, tenant, id, conversationID, turnID string, now time.Time) (MessageBinding, error) {
	_, err := repository.pool.Exec(ctx, `UPDATE lark_channel_message_bindings SET conversation_id=$4,turn_id=$5,state=$6,updated_at=$7 WHERE provider=$1 AND tenant_id=$2 AND external_message_id=$3 AND state=$8`, provider, tenant, id, conversationID, turnID, MessageSubmitted, now, MessagePending)
	if err != nil {
		return MessageBinding{}, err
	}
	got, err := scanMessage(repository.pool.QueryRow(ctx, `SELECT `+messageColumns+` FROM lark_channel_message_bindings WHERE provider=$1 AND tenant_id=$2 AND external_message_id=$3`, provider, tenant, id))
	if err != nil {
		return MessageBinding{}, err
	}
	if got.State != MessageSubmitted || got.TurnID != turnID || got.ConversationID != conversationID {
		return MessageBinding{}, ErrIdempotencyConflict
	}
	return got, nil
}
func (repository *PostgresRepository) EnqueueOutbox(ctx context.Context, value Outbox) (Outbox, error) {
	_, err := repository.pool.Exec(ctx, `INSERT INTO lark_channel_outbox(id,dedupe_key,kind,payload,state,attempts,available_at,lease_owner,lease_token,lease_until,last_error,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) ON CONFLICT(dedupe_key) DO NOTHING`, value.ID, value.DedupeKey, value.Kind, value.Payload, value.State, value.Attempts, value.AvailableAt, value.LeaseOwner, value.LeaseToken, value.LeaseUntil, value.LastError, value.CreatedAt, value.UpdatedAt)
	if err != nil {
		return Outbox{}, err
	}
	return scanOutbox(repository.pool.QueryRow(ctx, `SELECT id,dedupe_key,kind,payload,state,attempts,available_at,lease_owner,lease_token,lease_until,last_error,created_at,updated_at,delivered_at,dead_lettered_at FROM lark_channel_outbox WHERE dedupe_key=$1`, value.DedupeKey))
}
func (repository *PostgresRepository) ClaimOutbox(ctx context.Context, worker string, now time.Time, ttl time.Duration, limit int) ([]Outbox, error) {
	return repository.claimOutboxScope(ctx, worker, now, ttl, limit, "", "")
}

func (repository *PostgresRepository) ClaimChannelOutbox(ctx context.Context, worker string, now time.Time, ttl time.Duration, limit int, provider, tenant string) ([]Outbox, error) {
	if provider == "" || tenant == "" {
		return nil, ErrInvalid
	}
	return repository.claimOutboxScope(ctx, worker, now, ttl, limit, provider, tenant)
}

func (repository *PostgresRepository) claimOutboxScope(ctx context.Context, worker string, now time.Time, ttl time.Duration, limit int, provider, tenant string) ([]Outbox, error) {
	if worker == "" || ttl <= 0 || limit <= 0 {
		return nil, ErrInvalid
	}
	until := now.Add(ttl)
	filter := ""
	args := []any{now, limit, worker, until}
	if provider != "" {
		filter = ` AND convert_from(payload,'UTF8')::jsonb->>'provider'=$5 AND convert_from(payload,'UTF8')::jsonb->>'tenantId'=$6`
		args = append(args, provider, tenant)
	}
	rows, err := repository.pool.Query(ctx, `WITH candidates AS (SELECT id FROM lark_channel_outbox WHERE ((state='queued' AND available_at <= $1) OR (state='leased' AND lease_until <= $1))`+filter+` ORDER BY available_at,id FOR UPDATE SKIP LOCKED LIMIT $2) UPDATE lark_channel_outbox o SET state='leased',attempts=o.attempts+1,lease_owner=$3,lease_token=md5(o.id || '|' || $3 || '|' || $1::text),lease_until=$4,updated_at=$1 FROM candidates WHERE o.id=candidates.id RETURNING o.id,o.dedupe_key,o.kind,o.payload,o.state,o.attempts,o.available_at,o.lease_owner,o.lease_token,o.lease_until,o.last_error,o.created_at,o.updated_at,o.delivered_at,o.dead_lettered_at`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []Outbox{}
	for rows.Next() {
		value, scanErr := scanOutbox(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}
func (repository *PostgresRepository) MarkOutboxDelivered(ctx context.Context, id, worker, token string, now time.Time) error {
	tag, err := repository.pool.Exec(ctx, `UPDATE lark_channel_outbox SET state='delivered',delivered_at=$4,updated_at=$4,lease_owner='',lease_token='',lease_until=NULL WHERE id=$1 AND state='leased' AND lease_owner=$2 AND lease_token=$3`, id, worker, token, now)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}
func (repository *PostgresRepository) RetryOutbox(ctx context.Context, id, worker, token string, retryAt time.Time, reason string, max int) error {
	if max < 1 {
		return ErrInvalid
	}
	tag, err := repository.pool.Exec(ctx, `UPDATE lark_channel_outbox SET state=CASE WHEN attempts >= $6 THEN 'dead_letter' ELSE 'queued' END,available_at=CASE WHEN attempts >= $6 THEN available_at ELSE $4 END,last_error=$5,dead_lettered_at=CASE WHEN attempts >= $6 THEN now() ELSE NULL END,lease_owner='',lease_token='',lease_until=NULL,updated_at=now() WHERE id=$1 AND state='leased' AND lease_owner=$2 AND lease_token=$3`, id, worker, token, retryAt, reason, max)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}

func scanReceipt(row pgx.Row) (EventReceipt, error) {
	var value EventReceipt
	err := row.Scan(&value.Provider, &value.TenantID, &value.EventID, &value.PayloadSHA256, &value.State, &value.FailureCode, &value.ReceivedAt, &value.UpdatedAt)
	return value, normalizeNotFound(err)
}
func scanThread(row pgx.Row) (ThreadBinding, error) {
	var value ThreadBinding
	err := row.Scan(&value.Provider, &value.TenantID, &value.ExternalChatID, &value.ExternalThreadID, &value.UserID, &value.WorkspaceID, &value.AgentBotID, &value.ConversationID, &value.CreatedAt, &value.UpdatedAt)
	return value, normalizeNotFound(err)
}

const messageColumns = `provider,tenant_id,external_message_id,event_id,external_chat_id,external_thread_id,sender_external_id,user_id,workspace_id,agent_bot_id,conversation_id,submit_key,turn_id,state,created_at,updated_at`

func scanChatBinding(row interface{ Scan(...any) error }) (ChatBinding, error) {
	var value ChatBinding
	err := row.Scan(&value.Provider, &value.TenantID, &value.ExternalChatID, &value.ChatType, &value.UserID, &value.WorkspaceID, &value.AgentBotID, &value.Enabled, &value.Revision, &value.UpdatedBy, &value.CreatedAt, &value.UpdatedAt)
	return value, normalizeNotFound(err)
}
func scanMessage(row pgx.Row) (MessageBinding, error) {
	var value MessageBinding
	err := row.Scan(&value.Provider, &value.TenantID, &value.ExternalMessageID, &value.EventID, &value.ExternalChatID, &value.ExternalThreadID, &value.SenderExternalID, &value.UserID, &value.WorkspaceID, &value.AgentBotID, &value.ConversationID, &value.SubmitKey, &value.TurnID, &value.State, &value.CreatedAt, &value.UpdatedAt)
	return value, normalizeNotFound(err)
}
func scanOutbox(row interface{ Scan(...any) error }) (Outbox, error) {
	var value Outbox
	err := row.Scan(&value.ID, &value.DedupeKey, &value.Kind, &value.Payload, &value.State, &value.Attempts, &value.AvailableAt, &value.LeaseOwner, &value.LeaseToken, &value.LeaseUntil, &value.LastError, &value.CreatedAt, &value.UpdatedAt, &value.DeliveredAt, &value.DeadLetteredAt)
	return value, normalizeNotFound(err)
}
func normalizeNotFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

var _ Repository = (*PostgresRepository)(nil)
var _ ReplyCandidateSource = (*PostgresRepository)(nil)
