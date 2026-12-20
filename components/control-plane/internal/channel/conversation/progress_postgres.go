package conversation

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"time"
)

// ProgressDedupeKey is the durable identity of one Turn's progress card. The
// design's dedupe key is `turnId + kind + sequence`; sequence never widens the
// key here because a Turn keeps exactly one card row and one outbox row, which
// is what makes an in-place patch possible instead of a second message.
func ProgressDedupeKey(locator ThreadLocator, turnID string) string {
	return "progress:" + locator.Provider + ":" + locator.TenantID + ":" + turnID
}

// ListPendingChatTurns pages over submitted channel bindings that have not
// received their terminal card patch. It intentionally does not join
// workspace_agent_turns: personal Agent sessions keep that state in local
// SQLite and are projected through Workspace Agent's application port.
func (repository *PostgresRepository) ListPendingChatTurns(ctx context.Context, provider, tenant string, cursor PendingChatTurnCursor, limit int) ([]PendingChatTurn, error) {
	if strings.TrimSpace(provider) == "" || strings.TrimSpace(tenant) == "" || limit <= 0 {
		return nil, ErrInvalid
	}
	rows, err := repository.pool.Query(ctx, `SELECT mb.provider,mb.tenant_id,tb.external_chat_id,mb.external_thread_id,
mb.external_message_id,mb.user_id,mb.workspace_id,mb.agent_bot_id,mb.conversation_id,mb.turn_id,
COALESCE(card.card_message_id,''),mb.created_at
FROM lark_channel_message_bindings mb
JOIN lark_channel_thread_bindings tb ON tb.provider=mb.provider AND tb.tenant_id=mb.tenant_id
 AND tb.external_chat_id=mb.external_chat_id AND tb.external_thread_id=mb.external_thread_id
 AND tb.conversation_id=mb.conversation_id
LEFT JOIN lark_channel_progress_cards card ON card.provider=mb.provider AND card.tenant_id=mb.tenant_id AND card.turn_id=mb.turn_id
WHERE mb.provider=$1 AND mb.tenant_id=$2 AND mb.state='submitted' AND mb.turn_id<>'' AND (card.turn_id IS NULL OR card.terminal=false)
 AND (($3::timestamptz IS NULL) OR (mb.created_at,mb.external_message_id) > ($3,$4))
ORDER BY mb.created_at,mb.external_message_id LIMIT $5`, provider, tenant, nullableCursorTime(cursor.CreatedAt), cursor.ExternalMessageID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := make([]PendingChatTurn, 0, limit)
	for rows.Next() {
		var value PendingChatTurn
		if err = rows.Scan(&value.Locator.Provider, &value.Locator.TenantID, &value.Locator.ExternalChatID, &value.Locator.ExternalThreadID,
			&value.ExternalMessageID, &value.UserID, &value.WorkspaceID, &value.AgentBotID, &value.ConversationID, &value.TurnID,
			&value.CardMessageID, &value.CreatedAt); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func nullableCursorTime(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return value.UTC()
}

const progressCandidateColumns = `mb.provider,mb.tenant_id,tb.external_chat_id,mb.external_thread_id,mb.conversation_id,mb.turn_id,
turn.status,turn.failure_message,turn.failure_code,turn.created_at,turn.completed_at,
COALESCE(plan.payload,'{}'::jsonb),COALESCE(tools.payloads,'[]'::jsonb),COALESCE(acp.sequence,0),COALESCE(card.card_message_id,'')`

// progressCandidateJoins projects the newest plan frame, the newest tool
// frames and the highest native-session sequence of each Turn. Only the last
// few tool frames are read: the card shows one current tool, and the deferred
// MCP startup noise is skipped by the relay, so a small window is enough.
const progressCandidateJoins = `FROM lark_channel_message_bindings mb
JOIN lark_channel_thread_bindings tb ON tb.provider=mb.provider AND tb.tenant_id=mb.tenant_id AND tb.external_chat_id=mb.external_chat_id AND tb.external_thread_id=mb.external_thread_id AND tb.conversation_id=mb.conversation_id
JOIN workspace_agent_turns turn ON turn.id=mb.turn_id
LEFT JOIN lark_channel_progress_cards card ON card.provider=mb.provider AND card.tenant_id=mb.tenant_id AND card.turn_id=mb.turn_id
LEFT JOIN LATERAL (SELECT event.payload FROM workspace_agent_events event WHERE event.turn_id=mb.turn_id AND event.type='agent.acp' AND event.payload->>'kind'='plan' ORDER BY event.sequence DESC LIMIT 1) plan ON true
LEFT JOIN LATERAL (SELECT jsonb_agg(recent.payload ORDER BY recent.sequence DESC) AS payloads FROM (SELECT event.payload,event.sequence FROM workspace_agent_events event WHERE event.turn_id=mb.turn_id AND event.type='agent.acp' AND event.payload->>'kind'='tool' ORDER BY event.sequence DESC LIMIT 5) recent) tools ON true
LEFT JOIN LATERAL (SELECT max(event.sequence) AS sequence FROM workspace_agent_events event WHERE event.turn_id=mb.turn_id AND event.type='agent.acp') acp ON true
WHERE mb.state='submitted' AND (card.turn_id IS NULL OR card.terminal=false)`

// ListProgressCandidates returns the Turns of this channel whose card may need
// an update: every submitted message binding whose Turn has not had its final
// patch yet. A terminal Turn is returned once more so the card can be patched
// to its final state, and then never again.
func (repository *PostgresRepository) ListProgressCandidates(ctx context.Context, limit int) ([]ProgressCandidate, error) {
	if limit <= 0 {
		return nil, ErrInvalid
	}
	rows, err := repository.pool.Query(ctx, `SELECT `+progressCandidateColumns+`
`+progressCandidateJoins+`
ORDER BY turn.created_at,mb.turn_id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []ProgressCandidate{}
	for rows.Next() {
		var value ProgressCandidate
		var plan, tools []byte
		if err = rows.Scan(&value.Locator.Provider, &value.Locator.TenantID, &value.Locator.ExternalChatID, &value.Locator.ExternalThreadID, &value.ConversationID, &value.TurnID,
			&value.TurnStatus, &value.FailureMessage, &value.FailureCode, &value.StartedAt, &value.CompletedAt, &plan, &tools, &value.Sequence, &value.CardMessageID); err != nil {
			return nil, err
		}
		value.PlanEvent = json.RawMessage(plan)
		if err = json.Unmarshal(tools, &value.ToolEvents); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

// tableExists caches a positive answer: a table is never dropped at runtime,
// and the catalog lookup must not run on every relay tick once it is there.
func (repository *PostgresRepository) tableExists(ctx context.Context, name string) (bool, error) {
	cached := repository.knownTables(name)
	if cached != nil && cached.Load() {
		return true, nil
	}
	var present bool
	if err := repository.pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, name).Scan(&present); err != nil {
		return false, err
	}
	if present && cached != nil {
		cached.Store(true)
	}
	return present, nil
}

func (repository *PostgresRepository) knownTables(name string) *atomic.Bool {
	value, _ := repository.tables.LoadOrStore(name, &atomic.Bool{})
	flag, _ := value.(*atomic.Bool)
	return flag
}

// UpsertProgress claims the right to update one Turn's card and, when the
// claim succeeds, rewrites its single outbox row. The claim enforces both
// design rules in SQL so concurrent relay workers cannot double-post:
// an unchanged digest is dropped, and an update within throttle of the last
// one is dropped unless it is the terminal patch.
func (repository *PostgresRepository) UpsertProgress(ctx context.Context, snapshot ProgressSnapshot, now time.Time, throttle time.Duration) (Outbox, bool, error) {
	if !snapshot.valid() || throttle < 0 {
		return Outbox{}, false, ErrInvalid
	}
	payload, err := json.Marshal(outboxPayload{Provider: snapshot.Locator.Provider, TenantID: snapshot.Locator.TenantID, ExternalChatID: snapshot.Locator.ExternalChatID, ExternalThreadID: snapshot.Locator.ExternalThreadID,
		ConversationID: snapshot.ConversationID, TurnID: snapshot.TurnID, Card: &snapshot.Card, Sequence: snapshot.Sequence})
	if err != nil {
		return Outbox{}, false, ErrInvalid
	}
	now = now.UTC()
	terminal := snapshot.Card.Terminal()
	digest := snapshot.Card.Digest()
	transaction, err := repository.pool.Begin(ctx)
	if err != nil {
		return Outbox{}, false, err
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	if _, err = transaction.Exec(ctx, `INSERT INTO lark_channel_progress_cards(provider,tenant_id,turn_id,external_chat_id,external_thread_id,conversation_id,created_at,updated_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$7) ON CONFLICT(provider,tenant_id,turn_id) DO NOTHING`,
		snapshot.Locator.Provider, snapshot.Locator.TenantID, snapshot.TurnID, snapshot.Locator.ExternalChatID, snapshot.Locator.ExternalThreadID, snapshot.ConversationID, now); err != nil {
		return Outbox{}, false, err
	}
	claim, err := transaction.Exec(ctx, `UPDATE lark_channel_progress_cards SET digest=$4,sequence=$5,terminal=$6,enqueued_at=$7,updated_at=$7
WHERE provider=$1 AND tenant_id=$2 AND turn_id=$3 AND terminal=false AND digest<>$4 AND ($6 OR enqueued_at IS NULL OR enqueued_at <= $7::timestamptz - make_interval(secs => $8::double precision))`,
		snapshot.Locator.Provider, snapshot.Locator.TenantID, snapshot.TurnID, digest, int64(snapshot.Sequence), terminal, now, throttle.Seconds())
	if err != nil {
		return Outbox{}, false, err
	}
	if claim.RowsAffected() != 1 {
		return Outbox{}, false, nil
	}
	dedupe := ProgressDedupeKey(snapshot.Locator, snapshot.TurnID)
	// The card row is the only dedupe authority, so the outbox row is rewritten
	// in place and re-queued. Revoking a running lease is safe: the delivery
	// that loses it has already recorded any card it created, and patching the
	// same card twice is a no-op for the reader.
	row, err := scanOutbox(transaction.QueryRow(ctx, `INSERT INTO lark_channel_outbox(id,dedupe_key,kind,payload,state,attempts,available_at,last_error,created_at,updated_at)
VALUES($1,$1,$2,$3,'queued',0,$4,'',$4,$4)
ON CONFLICT(dedupe_key) DO UPDATE SET payload=EXCLUDED.payload,state='queued',attempts=0,available_at=$4,lease_owner='',lease_token='',lease_until=NULL,last_error='',updated_at=$4,delivered_at=NULL,dead_lettered_at=NULL
RETURNING id,dedupe_key,kind,payload,state,attempts,available_at,lease_owner,lease_token,lease_until,last_error,created_at,updated_at,delivered_at,dead_lettered_at`, dedupe, OutboxKindProgress, payload, now))
	if err != nil {
		return Outbox{}, false, err
	}
	if err = transaction.Commit(ctx); err != nil {
		return Outbox{}, false, err
	}
	return row, true, nil
}

func (repository *PostgresRepository) ProgressCardMessageID(ctx context.Context, key ProgressKey) (string, error) {
	if !key.Valid() {
		return "", ErrInvalid
	}
	var messageID string
	err := repository.pool.QueryRow(ctx, `SELECT card_message_id FROM lark_channel_progress_cards WHERE provider=$1 AND tenant_id=$2 AND turn_id=$3`, key.Provider, key.TenantID, key.TurnID).Scan(&messageID)
	return messageID, normalizeNotFound(err)
}

// RecordProgressCardMessageID stores the created card's message id. The first
// write wins: a lost lease must never replace the message a later patch needs.
func (repository *PostgresRepository) RecordProgressCardMessageID(ctx context.Context, key ProgressKey, messageID string, now time.Time) error {
	if !key.Valid() || strings.TrimSpace(messageID) == "" {
		return ErrInvalid
	}
	_, err := repository.pool.Exec(ctx, `UPDATE lark_channel_progress_cards SET card_message_id=$4,updated_at=$5 WHERE provider=$1 AND tenant_id=$2 AND turn_id=$3 AND card_message_id=''`,
		key.Provider, key.TenantID, key.TurnID, messageID, now.UTC())
	return err
}

var _ ProgressStore = (*PostgresRepository)(nil)
