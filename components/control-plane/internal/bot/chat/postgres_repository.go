package workspaceagent

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

type PostgresRepository struct {
	pool          *pgxpool.Pool
	AssistantOnly bool
	eventWake     func(context.Context, string) (<-chan struct{}, func(), error)
}

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, ErrInvalid
	}
	return &PostgresRepository{pool: pool}, nil
}

func (r *PostgresRepository) Migrate(ctx context.Context) error {
	entries, err := migrationFiles.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("read workspace agent migrations: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		body, readErr := migrationFiles.ReadFile("migrations/" + entry.Name())
		if readErr != nil {
			return fmt.Errorf("read workspace agent migration %s: %w", entry.Name(), readErr)
		}
		if _, err = r.pool.Exec(ctx, string(body)); err != nil {
			return fmt.Errorf("migrate workspace agent %s: %w", entry.Name(), err)
		}
	}
	return nil
}

type scanner interface{ Scan(...any) error }

const turnColumns = `id,conversation_id,workspace_id,user_id::text,message_id,retry_source_turn_id,personal_memory_snapshot_id,personal_memory_snapshot_sha256,request_sha256,model_gateway_id,model_gateway_revision,model_credential_revision,model_logical_name,model_provider_id,model_id,model_protocol,model_base_url,model_context_window_tokens,model_max_output_tokens,design_session,work_mode,status,revision,next_event_sequence,failure_code,failure_message,created_at,updated_at,completed_at,instructions,model_credential_user_id,thinking,queue_priority,mcp_selection,model_pricing,model_subscription_revision,suppress_memory_capture,model_input_modalities`
const jobColumns = `run_id,turn_id,workspace_id,user_id::text,idempotency_key,request_sha256,state,attempts,available_at,lease_owner,lease_token,lease_until,checkpoint,failure_code,failure_message,accepted_at,updated_at,completed_at`
const messageColumns = `id,conversation_id,role,text,action,created_at,delivered_at,turn_id,skill_references,message_reference,content,content_revision`
const eventColumns = `event_id,turn_id,sequence,type,payload,occurred_at`
const proposalColumns = `id,conversation_id,turn_id,workspace_id,user_id::text,kind,summary,payload,status,revision,COALESCE(decision,''),COALESCE(decision_key,''),result,created_at,updated_at,decided_at,applied_at`
const conversationColumns = `id,user_id::text,workspace_id,conversation_type,title,action_mode_requested,action_mode_revision,agent_bot_id,agent_bot_revision,environment_generation,runtime_id,assistant_features,created_at,updated_at,parent_conversation_id,parent_message_id,context_start_at`

func scanTurn(row scanner) (Turn, error) {
	var turn Turn
	var status string
	var designSession []byte
	var instructions []byte
	var thinking []byte
	var mcpSelection []byte
	var modelPricing []byte
	var modelInputModalities []byte
	var retrySourceTurnID *string
	if err := row.Scan(&turn.ID, &turn.ConversationID, &turn.WorkspaceID, &turn.UserID, &turn.MessageID, &retrySourceTurnID, &turn.PersonalMemorySnapshotID, &turn.PersonalMemorySnapshotSHA256, &turn.RequestSHA256, &turn.Model.GatewayID, &turn.Model.GatewayRevision, &turn.Model.CredentialRevision, &turn.Model.LogicalModel, &turn.Model.ProviderID, &turn.Model.ModelID, &turn.Model.Protocol, &turn.Model.BaseURL, &turn.Model.ContextWindowTokens, &turn.Model.MaxOutputTokens, &designSession, &turn.WorkMode, &status, &turn.Revision, &turn.NextEventSequence, &turn.FailureCode, &turn.FailureMessage, &turn.CreatedAt, &turn.UpdatedAt, &turn.CompletedAt, &instructions, &turn.Model.CredentialUserID, &thinking, &turn.QueuePriority, &mcpSelection, &modelPricing, &turn.Model.SubscriptionRevision, &turn.SuppressMemoryCapture, &modelInputModalities); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Turn{}, ErrNotFound
		}
		return Turn{}, err
	}
	if len(modelInputModalities) > 0 && string(modelInputModalities) != "null" && string(modelInputModalities) != "[]" {
		if err := json.Unmarshal(modelInputModalities, &turn.Model.InputModalities); err != nil {
			return Turn{}, err
		}
	}
	if err := json.Unmarshal(modelPricing, &turn.Model.Pricing); err != nil {
		return Turn{}, err
	}
	if retrySourceTurnID != nil {
		turn.RetrySourceTurnID = *retrySourceTurnID
	}
	turn.Status = TurnStatus(status)
	if len(mcpSelection) > 0 && string(mcpSelection) != "null" {
		if err := json.Unmarshal(mcpSelection, &turn.MCPSelection); err != nil {
			return Turn{}, err
		}
	}
	if len(thinking) > 0 && string(thinking) != "null" {
		if err := json.Unmarshal(thinking, &turn.Thinking); err != nil {
			return Turn{}, err
		}
	}
	if len(designSession) > 0 && string(designSession) != "null" && string(designSession) != "{}" {
		turn.DesignSession = &DesignSession{}
		if err := json.Unmarshal(designSession, turn.DesignSession); err != nil {
			return Turn{}, err
		}
	}
	if len(instructions) > 0 && string(instructions) != "null" {
		if err := json.Unmarshal(instructions, &turn.Instructions); err != nil {
			return Turn{}, err
		}
	}
	return turn, nil
}

func scanJob(row scanner) (Job, error) {
	var job Job
	var state string
	var owner, token *string
	var checkpoint []byte
	if err := row.Scan(&job.RunID, &job.TurnID, &job.WorkspaceID, &job.UserID, &job.IdempotencyKey, &job.RequestSHA256, &state, &job.Attempts, &job.AvailableAt, &owner, &token, &job.LeaseUntil, &checkpoint, &job.FailureCode, &job.FailureMessage, &job.AcceptedAt, &job.UpdatedAt, &job.CompletedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Job{}, ErrJobUnavailable
		}
		return Job{}, err
	}
	job.State, job.Checkpoint = JobState(state), append(json.RawMessage(nil), checkpoint...)
	if owner != nil {
		job.LeaseOwner = *owner
	}
	if token != nil {
		job.LeaseToken = *token
	}
	return job, nil
}

func scanEvent(row scanner) (Event, error) {
	var event Event
	var cursor int64
	var data []byte
	if err := row.Scan(&cursor, &event.TurnID, &event.Sequence, &event.Type, &data, &event.OccurredAt); err != nil {
		return Event{}, err
	}
	if cursor < 1 {
		return Event{}, ErrInvalid
	}
	event.Cursor = uint64(cursor)
	event.Data = append(json.RawMessage(nil), data...)
	return event, nil
}

func scanConversation(row scanner) (Conversation, error) {
	var conversation Conversation
	var assistantFeatures []string
	if err := row.Scan(&conversation.ID, &conversation.UserID, &conversation.WorkspaceID, &conversation.Type, &conversation.Title, &conversation.ActionMode, &conversation.ActionModeRevision, &conversation.AgentBotID, &conversation.AgentBotRevision, &conversation.EnvironmentGeneration, &conversation.RuntimeID, &assistantFeatures, &conversation.CreatedAt, &conversation.UpdatedAt, &conversation.ParentConversationID, &conversation.ParentMessageID, &conversation.ContextStartAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Conversation{}, ErrNotFound
		}
		return Conversation{}, err
	}
	for _, feature := range assistantFeatures {
		conversation.AssistantFeatures = append(conversation.AssistantFeatures, AssistantFeature(feature))
	}
	return conversation, nil
}

func scanProposal(row scanner) (ActionProposal, error) {
	var proposal ActionProposal
	var kind, status, decision string
	var payload, result []byte
	if err := row.Scan(&proposal.ID, &proposal.ConversationID, &proposal.TurnID, &proposal.WorkspaceID, &proposal.UserID, &kind, &proposal.Summary, &payload, &status, &proposal.Revision, &decision, &proposal.DecisionKey, &result, &proposal.CreatedAt, &proposal.UpdatedAt, &proposal.DecidedAt, &proposal.AppliedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ActionProposal{}, ErrNotFound
		}
		return ActionProposal{}, err
	}
	proposal.Kind, proposal.Status, proposal.Decision = ActionKind(kind), ProposalStatus(status), ProposalDecision(decision)
	proposal.Payload = append(json.RawMessage(nil), payload...)
	if len(result) > 0 {
		proposal.Result = &ActionResult{}
		if err := json.Unmarshal(result, proposal.Result); err != nil {
			return ActionProposal{}, err
		}
	}
	return proposal, nil
}

func scanMessage(row scanner) (Message, error) {
	var message Message
	var refs, reference, content []byte
	if err := row.Scan(&message.ID, &message.ConversationID, &message.Role, &message.Text, &message.Action, &message.CreatedAt, &message.DeliveredAt, &message.TurnID, &refs, &reference, &content, &message.ContentRevision); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Message{}, ErrNotFound
		}
		return Message{}, err
	}
	if err := json.Unmarshal(refs, &message.SkillReferences); err != nil {
		return Message{}, err
	}
	if len(reference) > 0 {
		if err := json.Unmarshal(reference, &message.MessageReference); err != nil {
			return Message{}, err
		}
	}
	if len(content) > 0 {
		if err := json.Unmarshal(content, &message.Content); err != nil {
			return Message{}, err
		}
	}
	return message, nil
}

func (r *PostgresRepository) existingAcceptance(ctx context.Context, query interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, workspaceID, userID, idempotencyKey, digest string) (Acceptance, error) {
	job, err := scanJob(query.QueryRow(ctx, "SELECT "+jobColumns+" FROM workspace_agent_turn_jobs WHERE workspace_id=$1 AND user_id=$2 AND idempotency_key=$3", workspaceID, userID, idempotencyKey))
	if err != nil {
		return Acceptance{}, err
	}
	if digest != "" && job.RequestSHA256 != digest {
		return Acceptance{}, ErrIdempotencyConflict
	}
	turn, err := scanTurn(query.QueryRow(ctx, "SELECT "+turnColumns+" FROM workspace_agent_turns WHERE id=$1", job.TurnID))
	if err != nil {
		return Acceptance{}, err
	}
	conversation, err := scanConversation(query.QueryRow(ctx, "SELECT "+conversationColumns+" FROM workspace_chat_conversations WHERE id=$1 AND deleted_at IS NULL", turn.ConversationID))
	if err != nil {
		return Acceptance{}, err
	}
	message, err := scanMessage(query.QueryRow(ctx, "SELECT "+messageColumns+" FROM workspace_chat_messages WHERE id=$1", turn.MessageID))
	if err != nil {
		return Acceptance{}, err
	}
	if err = query.QueryRow(ctx, "SELECT accepted_text FROM workspace_agent_turn_jobs WHERE run_id=$1", job.RunID).Scan(&message.Text); err != nil {
		return Acceptance{}, err
	}
	rows, err := query.Query(ctx, "SELECT "+eventColumns+" FROM workspace_agent_events WHERE turn_id=$1 ORDER BY event_id", turn.ID)
	if err != nil {
		return Acceptance{}, err
	}
	defer rows.Close()
	events := []Event{}
	for rows.Next() {
		event, scanErr := scanEvent(rows)
		if scanErr != nil {
			return Acceptance{}, scanErr
		}
		events = append(events, event)
	}
	if err = rows.Err(); err != nil {
		return Acceptance{}, err
	}
	return Acceptance{Conversation: conversation, Message: message, Turn: turn, Job: job, Events: events}, nil
}

func (r *PostgresRepository) GetTurnActionMode(ctx context.Context, userID, workspaceID, conversationID, turnID string) (ActionMode, error) {
	var data json.RawMessage
	err := r.pool.QueryRow(ctx, `SELECT event.payload FROM workspace_agent_events event
		JOIN workspace_agent_turns turn ON turn.id=event.turn_id
		JOIN workspace_chat_conversations conversation ON conversation.id=turn.conversation_id
		WHERE turn.id=$1 AND conversation.id=$2 AND conversation.user_id=$3 AND conversation.workspace_id=$4
		AND conversation.deleted_at IS NULL AND event.type='turn.accepted'`, turnID, conversationID, userID, workspaceID).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return acceptedActionMode(Event{Type: EventTurnAccepted, Data: data}), nil
}

func (r *PostgresRepository) FindAcceptance(ctx context.Context, workspaceID, userID, idempotencyKey string, kind ConversationType) (Acceptance, error) {
	if !ValidConversationType(kind) {
		return Acceptance{}, ErrInvalid
	}
	if r == nil || r.pool == nil || strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(userID) == "" || strings.TrimSpace(idempotencyKey) == "" {
		return Acceptance{}, ErrInvalid
	}
	accepted, err := r.existingAcceptance(ctx, r.pool, workspaceID, userID, idempotencyKey, "")
	if errors.Is(err, ErrJobUnavailable) {
		return Acceptance{}, ErrNotFound
	}
	return accepted, err
}

func (r *PostgresRepository) ListConversations(ctx context.Context, userID, workspaceID string, conversationType ConversationType) ([]Conversation, error) {
	if r == nil || r.pool == nil || strings.TrimSpace(userID) == "" || strings.TrimSpace(workspaceID) == "" || (conversationType != "" && !ValidConversationType(conversationType)) {
		return nil, ErrInvalid
	}
	rows, err := r.pool.Query(ctx, `SELECT `+conversationColumns+` FROM workspace_chat_conversations WHERE user_id=$1 AND workspace_id=$2 AND deleted_at IS NULL AND ($3='' OR conversation_type=$3) ORDER BY updated_at DESC,id`, userID, workspaceID, conversationType)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []Conversation{}
	for rows.Next() {
		value, scanErr := scanConversation(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) GetConversationBinding(ctx context.Context, userID, conversationID string) (Conversation, error) {
	if r == nil || r.pool == nil || userID == "" || conversationID == "" {
		return Conversation{}, ErrInvalid
	}
	return scanConversation(r.pool.QueryRow(ctx, `SELECT `+conversationColumns+` FROM workspace_chat_conversations WHERE id=$1 AND user_id=$2 AND deleted_at IS NULL`, conversationID, userID))
}

func (r *PostgresRepository) GetConversation(ctx context.Context, userID, workspaceID, conversationID string) (ConversationDetail, error) {
	if r == nil || r.pool == nil || strings.TrimSpace(userID) == "" || strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(conversationID) == "" {
		return ConversationDetail{}, ErrInvalid
	}
	conversation, err := scanConversation(r.pool.QueryRow(ctx, `SELECT `+conversationColumns+` FROM workspace_chat_conversations WHERE id=$1 AND user_id=$2 AND workspace_id=$3 AND deleted_at IS NULL`, conversationID, userID, workspaceID))
	if err != nil {
		return ConversationDetail{}, err
	}
	state, err := r.queueState(ctx, conversationID)
	if err != nil {
		return ConversationDetail{}, err
	}
	detail := ConversationDetail{Queue: state, Conversation: conversation, Messages: []Message{}, Turns: []Turn{}, Events: []Event{}, Proposals: []ActionProposal{}}
	allMessages := make([]Message, 0)
	messageByID := make(map[string]Message)
	messageRows, err := r.pool.Query(ctx, `SELECT `+messageColumns+` FROM workspace_chat_messages WHERE conversation_id=$1 ORDER BY delivered_at,id`, conversationID)
	if err != nil {
		return ConversationDetail{}, err
	}
	for messageRows.Next() {
		message, scanErr := scanMessage(messageRows)
		if scanErr != nil {
			messageRows.Close()
			return ConversationDetail{}, scanErr
		}
		allMessages = append(allMessages, message)
		messageByID[message.ID] = message
	}
	messageRows.Close()
	if err = messageRows.Err(); err != nil {
		return ConversationDetail{}, err
	}
	turnRows, err := r.pool.Query(ctx, `SELECT `+prefixed(turnColumns, "turn")+` FROM workspace_agent_turns turn JOIN workspace_agent_turn_jobs job ON job.turn_id=turn.id WHERE turn.conversation_id=$1 ORDER BY job.queue_sequence`, conversationID)
	if err != nil {
		return ConversationDetail{}, err
	}
	for turnRows.Next() {
		turn, scanErr := scanTurn(turnRows)
		if scanErr != nil {
			turnRows.Close()
			return ConversationDetail{}, scanErr
		}
		detail.Turns = append(detail.Turns, turn)
	}
	turnRows.Close()
	if err = turnRows.Err(); err != nil {
		return ConversationDetail{}, err
	}
	for index := range detail.Turns {
		message := messageByID[detail.Turns[index].MessageID]
		detail.Turns[index].Text = message.Text
		detail.Turns[index].SkillReferences = cloneSkillReferences(message.SkillReferences)
	}
	detail.Messages, detail.Conversation.StickyRecipient = projectConversationMessages(allMessages, detail.Turns), deriveConversationStickyRecipient(allMessages)
	eventRows, err := r.pool.Query(ctx, `SELECT event.event_id,event.turn_id,event.sequence,event.type,event.payload,event.occurred_at FROM workspace_agent_events event JOIN workspace_agent_turns turn ON turn.id=event.turn_id WHERE turn.conversation_id=$1 ORDER BY event.event_id`, conversationID)
	if err != nil {
		return ConversationDetail{}, err
	}
	defer eventRows.Close()
	for eventRows.Next() {
		event, scanErr := scanEvent(eventRows)
		if scanErr != nil {
			return ConversationDetail{}, scanErr
		}
		detail.Events = append(detail.Events, event)
	}
	if err = eventRows.Err(); err != nil {
		return ConversationDetail{}, err
	}
	eventRows.Close()
	proposalRows, err := r.pool.Query(ctx, `SELECT `+proposalColumns+` FROM workspace_agent_action_proposals WHERE conversation_id=$1 AND user_id=$2 AND workspace_id=$3 ORDER BY created_at,id`, conversationID, userID, workspaceID)
	if err != nil {
		return ConversationDetail{}, err
	}
	defer proposalRows.Close()
	for proposalRows.Next() {
		proposal, scanErr := scanProposal(proposalRows)
		if scanErr != nil {
			return ConversationDetail{}, scanErr
		}
		detail.Proposals = append(detail.Proposals, proposal)
	}
	return detail, proposalRows.Err()
}

func (r *PostgresRepository) RenameConversation(ctx context.Context, userID, workspaceID, conversationID, title string, now time.Time) (Conversation, error) {
	if r == nil || r.pool == nil {
		return Conversation{}, ErrInvalid
	}
	return scanConversation(r.pool.QueryRow(ctx, `UPDATE workspace_chat_conversations SET title=$4,updated_at=$5 WHERE id=$1 AND user_id=$2 AND workspace_id=$3 AND deleted_at IS NULL RETURNING `+conversationColumns, conversationID, userID, workspaceID, title, now))
}

func (r *PostgresRepository) DeleteConversation(ctx context.Context, userID, workspaceID, conversationID string, now time.Time) error {
	if r == nil || r.pool == nil {
		return ErrInvalid
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var ownedID string
	if err = tx.QueryRow(ctx, `SELECT id FROM workspace_chat_conversations WHERE id=$1 AND user_id=$2 AND workspace_id=$3 AND deleted_at IS NULL FOR UPDATE`, conversationID, userID, workspaceID).Scan(&ownedID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if err = checkAndCancelConversationWorkTx(ctx, tx, conversationID, now); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE workspace_chat_conversations SET deleted_at=$4,updated_at=$4 WHERE id=$1 AND user_id=$2 AND workspace_id=$3 AND deleted_at IS NULL`, conversationID, userID, workspaceID, now)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}
	return tx.Commit(ctx)
}

// SubscribeEvents establishes a replay-and-follow stream under the same
// owner-and-workspace predicate used by GetConversation. event_id is allocated
// once by PostgreSQL and is the only Conversation cursor; Turn.Sequence is
// intentionally not used here because it resets for each Turn.
func (r *PostgresRepository) SubscribeEvents(ctx context.Context, userID, workspaceID, conversationID string, afterCursor uint64) (EventSubscription, error) {
	if r == nil || r.pool == nil || ctx == nil || strings.TrimSpace(userID) == "" || strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(conversationID) == "" {
		return EventSubscription{}, ErrInvalid
	}
	var exists bool
	if err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_chat_conversations WHERE id=$1 AND user_id=$2 AND workspace_id=$3 AND deleted_at IS NULL)`, conversationID, userID, workspaceID).Scan(&exists); err != nil {
		return EventSubscription{}, err
	}
	if !exists {
		return EventSubscription{}, ErrNotFound
	}
	if r.eventWake == nil {
		return EventSubscription{}, ErrInvalid
	}
	wake, release, err := r.eventWake(ctx, conversationID)
	if err != nil {
		return EventSubscription{}, err
	}
	started := false
	defer func() {
		if !started {
			release()
		}
	}()
	backlog, err := r.conversationEventsAfter(ctx, userID, workspaceID, conversationID, afterCursor)
	if err != nil {
		return EventSubscription{}, err
	}
	cursor := afterCursor
	if len(backlog) > 0 {
		cursor = backlog[len(backlog)-1].Cursor
	}
	id, err := token()
	if err != nil {
		return EventSubscription{}, err
	}
	events := make(chan Event)
	started = true
	go r.streamConversationEvents(ctx, conversationEventStream{userID: userID, workspaceID: workspaceID, conversationID: conversationID, cursor: cursor, wake: wake, release: release, destination: events})
	return EventSubscription{ID: "workspace-agent-" + id, Backlog: backlog, Events: events}, nil
}

func (r *PostgresRepository) conversationEventsAfter(ctx context.Context, userID, workspaceID, conversationID string, afterCursor uint64) ([]Event, error) {
	if afterCursor > uint64(^uint64(0)>>1) {
		return nil, ErrInvalid
	}
	rows, err := r.pool.Query(ctx, `SELECT event.event_id,event.turn_id,event.sequence,event.type,event.payload,event.occurred_at
FROM workspace_agent_events event
JOIN workspace_agent_turns turn ON turn.id=event.turn_id
JOIN workspace_chat_conversations conversation ON conversation.id=turn.conversation_id
WHERE conversation.id=$1 AND conversation.user_id=$2 AND conversation.workspace_id=$3 AND conversation.deleted_at IS NULL AND event.event_id>$4
ORDER BY event.event_id LIMIT 256`, conversationID, userID, workspaceID, int64(afterCursor))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []Event{}
	for rows.Next() {
		event, scanErr := scanEvent(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, event)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) Cancel(ctx context.Context, userID, workspaceID, conversationID, turnID string, expectedRevision uint64, now time.Time) (Turn, Event, error) {
	if r == nil || r.pool == nil || userID == "" || workspaceID == "" || conversationID == "" || turnID == "" || expectedRevision == 0 {
		return Turn{}, Event{}, ErrInvalid
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Turn{}, Event{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockPostgresEventConversation(ctx, tx, conversationID); err != nil {
		return Turn{}, Event{}, err
	}
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, conversationID); err != nil {
		return Turn{}, Event{}, err
	}
	current, err := scanTurn(tx.QueryRow(ctx, `SELECT `+turnColumns+` FROM workspace_agent_turns WHERE id=$1 AND conversation_id=$2 AND workspace_id=$3 AND user_id=$4 FOR UPDATE`, turnID, conversationID, workspaceID, userID))
	if err != nil {
		return Turn{}, Event{}, err
	}
	if current.Revision != expectedRevision || current.Status != TurnQueued && current.Status != TurnRunning {
		return Turn{}, Event{}, ErrConflict
	}
	canceled, err := scanTurn(tx.QueryRow(ctx, `UPDATE workspace_agent_turns SET status='canceled',revision=revision+1,next_event_sequence=next_event_sequence+1,updated_at=$2,completed_at=$2 WHERE id=$1 RETURNING `+turnColumns, turnID, now))
	if err != nil {
		return Turn{}, Event{}, err
	}
	command, err := tx.Exec(ctx, `UPDATE workspace_agent_turn_jobs SET state='canceled',lease_owner=NULL,lease_token=NULL,lease_until=NULL,updated_at=$2,completed_at=$2 WHERE turn_id=$1 AND state IN ('queued','leased')`, turnID, now)
	if err != nil {
		return Turn{}, Event{}, err
	}
	if command.RowsAffected() != 1 {
		return Turn{}, Event{}, ErrConflict
	}
	event := Event{TurnID: turnID, Sequence: canceled.NextEventSequence, Type: EventTurnCanceled, Data: json.RawMessage(`{"status":"canceled"}`), OccurredAt: now}
	var cursor int64
	if err = tx.QueryRow(ctx, `INSERT INTO workspace_agent_events(turn_id,sequence,type,payload,occurred_at) VALUES($1,$2,$3,$4,$5) RETURNING event_id`, event.TurnID, event.Sequence, event.Type, event.Data, event.OccurredAt).Scan(&cursor); err != nil {
		return Turn{}, Event{}, err
	}
	event.Cursor = uint64(cursor)
	if _, err = tx.Exec(ctx, `INSERT INTO workspace_agent_hosted_learning_refs(turn_id,conversation_id,user_id,workspace_id)
SELECT $1,c.id,c.user_id,c.workspace_id FROM workspace_chat_conversations c
WHERE c.id=$2 AND c.conversation_type='assistant_chat' AND c.deleted_at IS NULL
ON CONFLICT (turn_id) DO NOTHING`, turnID, conversationID); err != nil {
		return Turn{}, Event{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE workspace_chat_queue_controls SET editing_turn_id='',revision=revision+1 WHERE conversation_id=$1 AND editing_turn_id=$2`, conversationID, turnID); err != nil {
		return Turn{}, Event{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Turn{}, Event{}, err
	}
	return canceled, event, nil
}

func (r *PostgresRepository) LeaseActive(ctx context.Context, lease Lease) (bool, error) {
	if r == nil || r.pool == nil || lease.Job.RunID == "" || lease.Job.LeaseToken == "" {
		return false, ErrInvalid
	}
	var active bool
	err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_agent_turn_jobs job JOIN workspace_agent_turns turn ON turn.id=job.turn_id WHERE job.run_id=$1 AND job.state='leased' AND job.lease_token=$2 AND job.lease_until > clock_timestamp() AND turn.status IN ('queued','running'))`, lease.Job.RunID, lease.Job.LeaseToken).Scan(&active)
	return active, err
}

func appendProposalEvent(ctx context.Context, tx pgx.Tx, proposal ActionProposal, eventType EventType, now time.Time) error {
	var sequence uint64
	if err := tx.QueryRow(ctx, `UPDATE workspace_agent_turns SET next_event_sequence=next_event_sequence+1 WHERE id=$1 AND conversation_id=$2 AND workspace_id=$3 AND user_id=$4 RETURNING next_event_sequence`, proposal.TurnID, proposal.ConversationID, proposal.WorkspaceID, proposal.UserID).Scan(&sequence); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	payload, err := json.Marshal(map[string]any{"proposalId": proposal.ID, "kind": proposal.Kind, "status": proposal.Status, "revision": proposal.Revision})
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO workspace_agent_events(turn_id,sequence,type,payload,occurred_at) VALUES($1,$2,$3,$4,$5)`, proposal.TurnID, sequence, eventType, payload, now)
	return err
}

func (r *PostgresRepository) CreateProposal(ctx context.Context, proposal ActionProposal) (ActionProposal, error) {
	if r == nil || r.pool == nil || proposal.ID == "" || proposal.Status != ProposalPending || proposal.Revision != 1 || !agentruntime.ValidToolSchema(proposal.Payload) {
		return ActionProposal{}, ErrInvalid
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return ActionProposal{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockPostgresEventConversation(ctx, tx, proposal.ConversationID); err != nil {
		return ActionProposal{}, err
	}
	created, err := scanProposal(tx.QueryRow(ctx, `INSERT INTO workspace_agent_action_proposals(id,conversation_id,turn_id,workspace_id,user_id,kind,summary,payload,status,revision,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,'pending',1,$9,$10) RETURNING `+proposalColumns, proposal.ID, proposal.ConversationID, proposal.TurnID, proposal.WorkspaceID, proposal.UserID, proposal.Kind, proposal.Summary, proposal.Payload, proposal.CreatedAt, proposal.UpdatedAt))
	if err != nil {
		return ActionProposal{}, mapProposalError(err)
	}
	if err = appendProposalEvent(ctx, tx, created, EventProposalCreated, created.CreatedAt); err != nil {
		return ActionProposal{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ActionProposal{}, err
	}
	return created, nil
}

func (r *PostgresRepository) GetProposal(ctx context.Context, userID, workspaceID, proposalID string) (ActionProposal, error) {
	if r == nil || r.pool == nil || strings.TrimSpace(userID) == "" || strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(proposalID) == "" {
		return ActionProposal{}, ErrInvalid
	}
	return scanProposal(r.pool.QueryRow(ctx, `SELECT `+proposalColumns+` FROM workspace_agent_action_proposals WHERE id=$1 AND user_id=$2 AND workspace_id=$3`, proposalID, userID, workspaceID))
}

func (r *PostgresRepository) DecideProposal(ctx context.Context, userID, workspaceID, proposalID string, decision ProposalDecision, expectedRevision uint64, idempotencyKey string, now time.Time) (ActionProposal, bool, error) {
	if r == nil || r.pool == nil || userID == "" || workspaceID == "" || proposalID == "" || idempotencyKey == "" || expectedRevision == 0 || decision != ProposalApprove && decision != ProposalReject {
		return ActionProposal{}, false, ErrInvalid
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return ActionProposal{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockPostgresProposalEventConversation(ctx, tx, proposalID, userID, workspaceID); err != nil {
		return ActionProposal{}, false, err
	}
	current, err := scanProposal(tx.QueryRow(ctx, `SELECT `+proposalColumns+` FROM workspace_agent_action_proposals WHERE id=$1 AND user_id=$2 AND workspace_id=$3 FOR UPDATE`, proposalID, userID, workspaceID))
	if err != nil {
		return ActionProposal{}, false, err
	}
	if current.DecisionKey != "" {
		if current.DecisionKey != idempotencyKey || current.Decision != decision {
			return ActionProposal{}, false, ErrIdempotencyConflict
		}
		return current, current.Status == ProposalApproved, nil
	}
	if current.Status != ProposalPending || current.Revision != expectedRevision {
		return ActionProposal{}, false, ErrConflict
	}
	status, eventType := ProposalApproved, EventProposalApproved
	if decision == ProposalReject {
		status, eventType = ProposalRejected, EventProposalRejected
	}
	updated, err := scanProposal(tx.QueryRow(ctx, `UPDATE workspace_agent_action_proposals SET status=$2,revision=revision+1,decision=$3,decision_key=$4,updated_at=$5,decided_at=$5 WHERE id=$1 RETURNING `+proposalColumns, proposalID, status, decision, idempotencyKey, now))
	if err != nil {
		return ActionProposal{}, false, mapProposalError(err)
	}
	if err = appendProposalEvent(ctx, tx, updated, eventType, now); err != nil {
		return ActionProposal{}, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ActionProposal{}, false, err
	}
	return updated, decision == ProposalApprove, nil
}

func (r *PostgresRepository) CompleteProposal(ctx context.Context, proposalID, idempotencyKey string, result ActionResult, now time.Time) (ActionProposal, error) {
	if r == nil || r.pool == nil || proposalID == "" || idempotencyKey == "" || result.ResourceKind == "" || result.ResourceID == "" {
		return ActionProposal{}, ErrInvalid
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return ActionProposal{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = lockPostgresProposalEventConversation(ctx, tx, proposalID, "", ""); err != nil {
		return ActionProposal{}, err
	}
	current, err := scanProposal(tx.QueryRow(ctx, `SELECT `+proposalColumns+` FROM workspace_agent_action_proposals WHERE id=$1 FOR UPDATE`, proposalID))
	if err != nil {
		return ActionProposal{}, err
	}
	if current.Status == ProposalApplied && current.DecisionKey == idempotencyKey {
		return current, nil
	}
	if current.Status != ProposalApproved || current.DecisionKey != idempotencyKey {
		return ActionProposal{}, ErrConflict
	}
	resultJSON, err := json.Marshal(result)
	if err != nil {
		return ActionProposal{}, err
	}
	updated, err := scanProposal(tx.QueryRow(ctx, `UPDATE workspace_agent_action_proposals SET status='applied',revision=revision+1,result=$2,updated_at=$3,applied_at=$3 WHERE id=$1 RETURNING `+proposalColumns, proposalID, resultJSON, now))
	if err != nil {
		return ActionProposal{}, err
	}
	if err = appendProposalEvent(ctx, tx, updated, EventProposalApplied, now); err != nil {
		return ActionProposal{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ActionProposal{}, err
	}
	return updated, nil
}

func mapProposalError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23503":
			return ErrNotFound
		case "23505":
			return ErrIdempotencyConflict
		case "23514":
			return ErrInvalid
		}
	}
	return err
}

func validAccept(request AcceptRequest) bool {
	return (request.ActionMode == "" || ValidActionMode(request.ActionMode)) && request.Conversation.ID != "" && request.Conversation.UserID != "" && request.Conversation.WorkspaceID != "" && ValidConversationType(request.Conversation.Type) && request.Message.ID != "" && request.Message.ConversationID == request.Conversation.ID && request.Message.Role == "user" && request.Turn.ID != "" && request.Turn.ConversationID == request.Conversation.ID && request.Turn.UserID == request.Conversation.UserID && request.Turn.WorkspaceID == request.Conversation.WorkspaceID && request.Turn.MessageID == request.Message.ID && request.Turn.PersonalMemorySnapshotID != "" && validSHA256(request.Turn.PersonalMemorySnapshotSHA256) && validDesignSession(request.Turn.DesignSession) && request.Turn.Status == TurnQueued && request.Turn.Revision == 1 && request.Turn.NextEventSequence == 1 && request.Job.RunID != "" && request.Job.TurnID == request.Turn.ID && request.Job.State == JobQueued && request.Job.IdempotencyKey != "" && request.InitialEvent.TurnID == request.Turn.ID && request.InitialEvent.Sequence == 1 && request.InitialEvent.Type == EventTurnAccepted && initialEventMatchesQuestionResponse(request.InitialEvent, request.QuestionResponse) && validSHA256(request.Turn.RequestSHA256) && request.Turn.RequestSHA256 == request.Job.RequestSHA256
}

func (r *PostgresRepository) Accept(ctx context.Context, request AcceptRequest) (Acceptance, error) {
	if r.AssistantOnly && !hostedInControlPlane(request.Conversation.Type) {
		return Acceptance{}, ErrCapabilityUnavailable
	}
	if r == nil || r.pool == nil || !validAccept(request) {
		return Acceptance{}, ErrInvalid
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Acceptance{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Serialize one caller-owned idempotency key before looking it up.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1 || chr(31) || $2 || chr(31) || $3, 0))`, request.Job.WorkspaceID, request.Job.UserID, request.Job.IdempotencyKey); err != nil {
		return Acceptance{}, fmt.Errorf("lock workspace agent idempotency key: %w", err)
	}
	existing, err := r.existingAcceptance(ctx, tx, request.Job.WorkspaceID, request.Job.UserID, request.Job.IdempotencyKey, request.Job.RequestSHA256)
	if err == nil && request.ActionMode != "" && request.ActionMode != acceptanceActionMode(existing) {
		return Acceptance{}, ErrIdempotencyConflict
	}
	if err == nil || errors.Is(err, ErrIdempotencyConflict) {
		return existing, err
	}
	if !errors.Is(err, ErrJobUnavailable) {
		return Acceptance{}, fmt.Errorf("lookup workspace agent idempotency: %w", err)
	}
	if request.CreateConversation {
		if _, err = tx.Exec(ctx, `INSERT INTO workspace_chat_conversations(id,user_id,workspace_id,conversation_type,title,action_mode_requested,action_mode_revision,agent_bot_id,agent_bot_revision,environment_generation,runtime_id,assistant_features,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`, request.Conversation.ID, request.Conversation.UserID, request.Conversation.WorkspaceID, request.Conversation.Type, request.Conversation.Title, request.Conversation.ActionMode, request.Conversation.ActionModeRevision, request.Conversation.AgentBotID, request.Conversation.AgentBotRevision, request.Conversation.EnvironmentGeneration, request.Conversation.RuntimeID, assistantFeatureStrings(request.Conversation.AssistantFeatures), request.Conversation.CreatedAt, request.Conversation.UpdatedAt); err != nil {
			return Acceptance{}, ErrConflict
		}
	} else {
		if request.Conversation.Type == ConversationTypeAgentSession && request.Conversation.RuntimeID != "" {
			if _, err = tx.Exec(ctx, `SELECT 1 FROM workspace_chat_conversations WHERE id=$1 AND user_id=$2 AND workspace_id=$3 AND conversation_type=$4 AND deleted_at IS NULL FOR NO KEY UPDATE`, request.Conversation.ID, request.Conversation.UserID, request.Conversation.WorkspaceID, request.Conversation.Type); err != nil {
				return Acceptance{}, fmt.Errorf("lock workspace agent conversation before runtime selection: %w", err)
			}
		}
		current, updateErr := scanConversation(tx.QueryRow(ctx, `UPDATE workspace_chat_conversations SET action_mode_requested=CASE WHEN $8='' THEN action_mode_requested ELSE $8 END,action_mode_revision=action_mode_revision+CASE WHEN $8<>'' AND action_mode_requested<>$8 THEN 1 ELSE 0 END,runtime_id=CASE WHEN $5<>'' AND (runtime_id='' OR (conversation_type='agent_session' AND COALESCE(parent_conversation_id,'')='' AND NOT EXISTS (SELECT 1 FROM workspace_agent_turns WHERE conversation_id=$1))) THEN $5 ELSE runtime_id END,assistant_features=CASE WHEN $6='' OR $6=ANY(assistant_features) THEN assistant_features ELSE array_append(assistant_features,$6) END,updated_at=$4 WHERE id=$1 AND user_id=$2 AND workspace_id=$3 AND conversation_type=$7 AND deleted_at IS NULL AND (runtime_id='' OR runtime_id=$5 OR ($5<>'' AND conversation_type='agent_session' AND COALESCE(parent_conversation_id,'')='' AND NOT EXISTS (SELECT 1 FROM workspace_agent_turns WHERE conversation_id=$1))) RETURNING `+conversationColumns, request.Conversation.ID, request.Conversation.UserID, request.Conversation.WorkspaceID, request.Conversation.UpdatedAt, request.Conversation.RuntimeID, firstAssistantFeature(request.Conversation.AssistantFeatures), request.Conversation.Type, request.ActionMode))
		if updateErr != nil {
			if errors.Is(updateErr, ErrNotFound) && request.Conversation.RuntimeID != "" {
				return Acceptance{}, ErrConflict
			}
			return Acceptance{}, updateErr
		}
		request.Conversation = current
		if request.QuestionResponse != nil {
			turns, events, stateErr := loadQuestionContinuationState(ctx, tx, request.Conversation.ID)
			if stateErr != nil {
				return Acceptance{}, stateErr
			}
			if _, stateErr = validateQuestionContinuation(turns, events, request.QuestionResponse); stateErr != nil {
				return Acceptance{}, stateErr
			}
		}
	}
	if request.Turn.RetrySourceTurnID != "" {
		message, sourceErr := scanMessage(tx.QueryRow(ctx, `SELECT `+prefixed(messageColumns, "message")+`
			FROM workspace_agent_turns source
			JOIN workspace_agent_turn_jobs source_job ON source_job.turn_id=source.id
			JOIN workspace_chat_messages message ON message.id=source.message_id
			WHERE source.id=$1 AND source.user_id=$2 AND source.workspace_id=$3 AND source.conversation_id=$4 AND source.status='failed'
			  AND ($5::timestamptz IS NULL OR message.created_at >= $5)
			  AND NOT EXISTS (SELECT 1 FROM workspace_agent_turns active WHERE active.conversation_id=source.conversation_id AND active.status IN ('queued','running'))
			  AND NOT EXISTS (SELECT 1 FROM workspace_agent_turn_jobs later_job JOIN workspace_agent_turns later ON later.id=later_job.turn_id WHERE later.conversation_id=source.conversation_id AND later_job.queue_sequence > source_job.queue_sequence)
			  AND NOT EXISTS (SELECT 1 FROM workspace_chat_messages later_message WHERE later_message.conversation_id=source.conversation_id AND later_message.role='user' AND (later_message.created_at,later_message.id) > (message.created_at,message.id))
			  AND NOT EXISTS (SELECT 1 FROM workspace_agent_turns retry WHERE retry.retry_source_turn_id=source.id)
			FOR UPDATE OF source`, request.Turn.RetrySourceTurnID, request.Turn.UserID, request.Turn.WorkspaceID, request.Turn.ConversationID, request.Conversation.ContextStartAt))
		if sourceErr != nil {
			if errors.Is(sourceErr, ErrNotFound) {
				return Acceptance{}, ErrConflict
			}
			return Acceptance{}, sourceErr
		}
		if message.Role != "user" || message.Text != request.Message.Text || !sameSkillReferences(message.SkillReferences, request.Message.SkillReferences) {
			return Acceptance{}, ErrConflict
		}
		request.Message = message
		request.Turn.MessageID = message.ID
	} else if _, err = tx.Exec(ctx, `INSERT INTO workspace_chat_messages(id,conversation_id,role,text,action,created_at,turn_id,skill_references,message_reference) VALUES($1,$2,$3,$4,'',$5,$6,$7,$8)`, request.Message.ID, request.Message.ConversationID, request.Message.Role, request.Message.Text, request.Message.CreatedAt, request.Turn.ID, skillReferencesJSON(request.Message.SkillReferences), request.Message.MessageReference); err != nil {
		return Acceptance{}, err
	}
	designSession, marshalErr := json.Marshal(request.Turn.DesignSession)
	if marshalErr != nil {
		return Acceptance{}, ErrInvalid
	}
	modelPricing, marshalErr := json.Marshal(request.Turn.Model.Pricing)
	if marshalErr != nil {
		return Acceptance{}, ErrInvalid
	}
	if _, err = tx.Exec(ctx, `INSERT INTO workspace_agent_turns(id,conversation_id,workspace_id,user_id,message_id,retry_source_turn_id,personal_memory_snapshot_id,personal_memory_snapshot_sha256,request_sha256,model_gateway_id,model_gateway_revision,model_credential_revision,model_logical_name,model_provider_id,model_id,model_protocol,model_base_url,model_context_window_tokens,model_max_output_tokens,design_session,work_mode,status,revision,next_event_sequence,created_at,updated_at,instructions,model_credential_user_id,model_pricing,model_subscription_revision,suppress_memory_capture,model_input_modalities) VALUES($1,$2,$3,$4,$5,NULLIF($6,''),$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,'queued',1,1,$22,$23,$24,$25,$26,$27,$28,$29)`, request.Turn.ID, request.Turn.ConversationID, request.Turn.WorkspaceID, request.Turn.UserID, request.Turn.MessageID, request.Turn.RetrySourceTurnID, request.Turn.PersonalMemorySnapshotID, request.Turn.PersonalMemorySnapshotSHA256, request.Turn.RequestSHA256, request.Turn.Model.GatewayID, request.Turn.Model.GatewayRevision, request.Turn.Model.CredentialRevision, request.Turn.Model.LogicalModel, request.Turn.Model.ProviderID, request.Turn.Model.ModelID, request.Turn.Model.Protocol, request.Turn.Model.BaseURL, request.Turn.Model.ContextWindowTokens, request.Turn.Model.MaxOutputTokens, designSession, request.Turn.WorkMode, request.Turn.CreatedAt, request.Turn.UpdatedAt, instructionsJSON(request.Turn.Instructions), request.Turn.Model.CredentialUserID, modelPricing, request.Turn.Model.SubscriptionRevision, request.Turn.SuppressMemoryCapture, modelInputModalitiesJSON(request.Turn.Model.InputModalities)); err != nil {
		return Acceptance{}, mapAcceptError(err)
	}
	mcpSelection, err := json.Marshal(request.Turn.MCPSelection)
	if err != nil {
		return Acceptance{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE workspace_agent_turns SET mcp_selection=$2 WHERE id=$1`, request.Turn.ID, mcpSelection); err != nil {
		return Acceptance{}, err
	}
	thinking, err := json.Marshal(request.Turn.Thinking)
	if err != nil {
		return Acceptance{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE workspace_agent_turns SET thinking=$2 WHERE id=$1`, request.Turn.ID, thinking); err != nil {
		return Acceptance{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO workspace_agent_turn_jobs(run_id,turn_id,workspace_id,user_id,idempotency_key,request_sha256,state,available_at,checkpoint,accepted_at,updated_at,accepted_text) VALUES($1,$2,$3,$4,$5,$6,'queued',$7,$8,$9,$10,$11) ON CONFLICT (workspace_id,user_id,idempotency_key) DO NOTHING`, request.Job.RunID, request.Job.TurnID, request.Job.WorkspaceID, request.Job.UserID, request.Job.IdempotencyKey, request.Job.RequestSHA256, request.Job.AvailableAt, request.Job.Checkpoint, request.Job.AcceptedAt, request.Job.UpdatedAt, request.Message.Text); err != nil {
		return Acceptance{}, err
	}
	created, err := scanJob(tx.QueryRow(ctx, "SELECT "+jobColumns+" FROM workspace_agent_turn_jobs WHERE run_id=$1", request.Job.RunID))
	if err != nil {
		existing, lookupErr := r.existingAcceptance(ctx, tx, request.Job.WorkspaceID, request.Job.UserID, request.Job.IdempotencyKey, request.Job.RequestSHA256)
		if lookupErr != nil {
			return Acceptance{}, lookupErr
		}
		return existing, nil
	}
	initialEvent := freezeAcceptedActionMode(request.InitialEvent, request.Conversation.ActionMode)
	var initialCursor int64
	if err = tx.QueryRow(ctx, `INSERT INTO workspace_agent_events(turn_id,sequence,type,payload,occurred_at) VALUES($1,$2,$3,$4,$5) RETURNING event_id,occurred_at`, initialEvent.TurnID, initialEvent.Sequence, initialEvent.Type, initialEvent.Data, initialEvent.OccurredAt).Scan(&initialCursor, &initialEvent.OccurredAt); err != nil {
		return Acceptance{}, err
	}
	if initialCursor < 1 {
		return Acceptance{}, ErrInvalid
	}
	initialEvent.Cursor = uint64(initialCursor)
	if err = tx.Commit(ctx); err != nil {
		return Acceptance{}, err
	}
	return Acceptance{Conversation: request.Conversation, Message: request.Message, Turn: request.Turn, Job: created, Events: []Event{initialEvent}}, nil
}

func loadQuestionContinuationState(ctx context.Context, tx pgx.Tx, conversationID string) ([]Turn, []Event, error) {
	turnRows, err := tx.Query(ctx, `SELECT `+prefixed(turnColumns, "turn")+` FROM workspace_agent_turns turn JOIN workspace_agent_turn_jobs job ON job.turn_id=turn.id WHERE turn.conversation_id=$1 ORDER BY job.queue_sequence`, conversationID)
	if err != nil {
		return nil, nil, err
	}
	defer turnRows.Close()
	turns := make([]Turn, 0)
	for turnRows.Next() {
		turn, scanErr := scanTurn(turnRows)
		if scanErr != nil {
			return nil, nil, scanErr
		}
		turns = append(turns, turn)
	}
	if err = turnRows.Err(); err != nil {
		return nil, nil, err
	}
	eventRows, err := tx.Query(ctx, `SELECT event.event_id,event.turn_id,event.sequence,event.type,event.payload,event.occurred_at FROM workspace_agent_events event JOIN workspace_agent_turns turn ON turn.id=event.turn_id WHERE turn.conversation_id=$1 ORDER BY event.event_id`, conversationID)
	if err != nil {
		return nil, nil, err
	}
	defer eventRows.Close()
	events := make([]Event, 0)
	for eventRows.Next() {
		event, scanErr := scanEvent(eventRows)
		if scanErr != nil {
			return nil, nil, scanErr
		}
		events = append(events, event)
	}
	return turns, events, eventRows.Err()
}

func mapAcceptError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return ErrTurnActive
		case "23503":
			return ErrNotFound
		}
	}
	return err
}

func (r *PostgresRepository) Claim(ctx context.Context, request ClaimRequest) (Lease, error) {
	if r == nil || r.pool == nil || strings.TrimSpace(request.WorkerID) == "" || !validLeaseTTL(request.LeaseTTL) {
		return Lease{}, ErrInvalid
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return Lease{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	job, err := scanJob(tx.QueryRow(ctx, `WITH candidate AS (
 SELECT job.run_id FROM workspace_agent_turn_jobs job
 JOIN workspace_agent_turns turn ON turn.id=job.turn_id
 LEFT JOIN workspace_chat_queue_controls control ON control.conversation_id=turn.conversation_id
 WHERE COALESCE(control.paused,false)=false AND COALESCE(control.editing_turn_id,'')='' AND ((job.state='queued' AND job.available_at <= clock_timestamp()) OR (job.state='leased' AND job.lease_until <= clock_timestamp()))
 AND (NOT $4::boolean OR EXISTS(SELECT 1 FROM workspace_chat_conversations c WHERE c.id=turn.conversation_id AND c.conversation_type='assistant_chat'))
 AND NOT EXISTS (
   SELECT 1 FROM workspace_agent_turn_jobs earlier
   JOIN workspace_agent_turns earlier_turn ON earlier_turn.id=earlier.turn_id
   WHERE earlier_turn.conversation_id=turn.conversation_id
     AND earlier.state IN ('queued','leased') AND (earlier.queue_priority>job.queue_priority OR (earlier.queue_priority=job.queue_priority AND earlier.queue_sequence < job.queue_sequence))
 )
 AND NOT EXISTS (
   SELECT 1 FROM workspace_agent_turn_jobs active
   JOIN workspace_agent_turns active_turn ON active_turn.id=active.turn_id
   WHERE active_turn.conversation_id=turn.conversation_id AND active.run_id<>job.run_id
     AND active.state='leased' AND active.lease_until > clock_timestamp()
 )
 ORDER BY job.queue_priority DESC,job.queue_sequence FOR UPDATE OF job SKIP LOCKED LIMIT 1
) UPDATE workspace_agent_turn_jobs AS job SET state='leased',attempts=job.attempts+1,lease_owner=$1,lease_token=$2,lease_until=clock_timestamp()+($3::bigint * interval '1 microsecond'),updated_at=clock_timestamp()
FROM candidate WHERE job.run_id=candidate.run_id RETURNING `+prefixed(jobColumns, "job"), request.WorkerID, uuid.NewString(), request.LeaseTTL.Microseconds(), r.AssistantOnly))
	if errors.Is(err, ErrJobUnavailable) {
		return Lease{}, ErrJobUnavailable
	}
	if err != nil {
		return Lease{}, err
	}
	turn, err := scanTurn(tx.QueryRow(ctx, "SELECT "+turnColumns+" FROM workspace_agent_turns WHERE id=$1", job.TurnID))
	if err != nil {
		return Lease{}, err
	}
	if err = claimQueueControl(ctx, tx, turn.ConversationID); err != nil {
		return Lease{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE workspace_chat_messages SET delivered_at=COALESCE(delivered_at,GREATEST(clock_timestamp(),COALESCE((SELECT MAX(delivered_at)+interval '1 microsecond' FROM workspace_chat_messages WHERE conversation_id=$2 AND delivered_at IS NOT NULL),clock_timestamp()))) WHERE id=$1`, turn.MessageID, turn.ConversationID); err != nil {
		return Lease{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Lease{}, err
	}
	return Lease{Turn: turn, Job: job}, nil
}

func (r *PostgresRepository) Renew(ctx context.Context, lease Lease, ttl time.Duration) (Lease, error) {
	if r == nil || r.pool == nil || lease.Job.RunID == "" || lease.Job.LeaseToken == "" || !validLeaseTTL(ttl) {
		return Lease{}, ErrInvalid
	}
	job, err := scanJob(r.pool.QueryRow(ctx, `UPDATE workspace_agent_turn_jobs SET lease_until=clock_timestamp()+($3::bigint * interval '1 microsecond'),updated_at=clock_timestamp() WHERE run_id=$1 AND state='leased' AND lease_token=$2 AND lease_until > clock_timestamp() RETURNING `+jobColumns, lease.Job.RunID, lease.Job.LeaseToken, ttl.Microseconds()))
	if errors.Is(err, ErrJobUnavailable) {
		return Lease{}, ErrLeaseLost
	}
	if err != nil {
		return Lease{}, err
	}
	return Lease{Turn: lease.Turn, Job: job}, nil
}

func (r *PostgresRepository) Apply(ctx context.Context, lease Lease, update Update) (Lease, Event, error) {
	if r == nil || r.pool == nil || lease.Job.RunID == "" || lease.Job.LeaseToken == "" || !validUpdate(update) || update.Event.Type == "" {
		return Lease{}, Event{}, ErrInvalidTransition
	}
	if lease.Turn.Revision != update.ExpectedRevision {
		return Lease{}, Event{}, ErrLeaseLost
	}
	data := update.Event.Data
	if len(data) == 0 {
		data = json.RawMessage(`{}`)
	}
	if !json.Valid(data) {
		return Lease{}, Event{}, ErrInvalidTransition
	}
	tx, err := r.beginTurnEvent(ctx, lease.Turn.ID)
	if err != nil {
		return Lease{}, Event{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	locked, err := scanJob(tx.QueryRow(ctx, "SELECT "+jobColumns+` FROM workspace_agent_turn_jobs WHERE run_id=$1 AND state='leased' AND lease_token=$2 AND lease_until > clock_timestamp() FOR UPDATE`, lease.Job.RunID, lease.Job.LeaseToken))
	if errors.Is(err, ErrJobUnavailable) {
		return Lease{}, Event{}, ErrLeaseLost
	}
	if err != nil {
		return Lease{}, Event{}, err
	}
	if locked.TurnID != lease.Turn.ID {
		return Lease{}, Event{}, ErrLeaseLost
	}
	checkpoint := update.Checkpoint
	if len(checkpoint) == 0 {
		checkpoint = locked.Checkpoint
	}
	if len(checkpoint) == 0 {
		checkpoint = json.RawMessage(`{}`)
	}
	turnStatus, jobState := "running", "leased"
	completed, clearLease := false, false
	switch update.Disposition {
	case Complete:
		turnStatus, jobState, completed, clearLease = "succeeded", "succeeded", true, true
	case Retry:
		turnStatus, jobState, clearLease = "queued", "queued", true
	case Fail:
		turnStatus, jobState, completed, clearLease = "failed", "failed", true, true
	}
	turn, err := scanTurn(tx.QueryRow(ctx, `UPDATE workspace_agent_turns SET status=$2,revision=revision+1,next_event_sequence=next_event_sequence+1,failure_code=$3,failure_message=$4,updated_at=clock_timestamp(),completed_at=CASE WHEN $5 THEN clock_timestamp() ELSE NULL END WHERE id=$1 AND revision=$6 RETURNING `+turnColumns, locked.TurnID, turnStatus, update.FailureCode, update.FailureMessage, completed, update.ExpectedRevision))
	if errors.Is(err, ErrNotFound) {
		return Lease{}, Event{}, ErrLeaseLost
	}
	if err != nil {
		return Lease{}, Event{}, err
	}
	query := `UPDATE workspace_agent_turn_jobs SET state=$3,checkpoint=$4,available_at=CASE WHEN $5 THEN $6 ELSE available_at END,failure_code=$7,failure_message=$8,lease_owner=CASE WHEN $9 THEN NULL ELSE lease_owner END,lease_token=CASE WHEN $9 THEN NULL ELSE lease_token END,lease_until=CASE WHEN $9 THEN NULL ELSE lease_until END,completed_at=CASE WHEN $10 THEN clock_timestamp() ELSE NULL END,updated_at=clock_timestamp() WHERE run_id=$1 AND state='leased' AND lease_token=$2 AND lease_until > clock_timestamp() RETURNING ` + jobColumns
	job, err := scanJob(tx.QueryRow(ctx, query, locked.RunID, locked.LeaseToken, jobState, checkpoint, update.Disposition == Retry, update.RetryAt, update.FailureCode, update.FailureMessage, clearLease, completed))
	if errors.Is(err, ErrJobUnavailable) {
		return Lease{}, Event{}, ErrLeaseLost
	}
	if err != nil {
		return Lease{}, Event{}, err
	}
	if update.Disposition == Complete {
		deliveredMsg, insertErr := insertPGCompletedAssistantMessage(ctx, tx, turn, update.AssistantMessage)
		if insertErr != nil {
			return Lease{}, Event{}, insertErr
		}
		data = enrichTurnEventData(data, turn, deliveredMsg, "")
	} else if update.Event.Type == EventTurnRunning {
		data = enrichPGRunningEventData(ctx, tx, data, turn)
	}
	event := Event{TurnID: turn.ID, Sequence: turn.NextEventSequence, Type: update.Event.Type, Data: data, OccurredAt: time.Now().UTC()}
	var eventCursor int64
	if err = tx.QueryRow(ctx, `INSERT INTO workspace_agent_events(turn_id,sequence,type,payload,occurred_at) VALUES($1,$2,$3,$4,clock_timestamp()) RETURNING event_id,occurred_at`, event.TurnID, event.Sequence, event.Type, event.Data).Scan(&eventCursor, &event.OccurredAt); err != nil {
		return Lease{}, Event{}, err
	}
	if eventCursor < 1 {
		return Lease{}, Event{}, ErrInvalid
	}
	event.Cursor = uint64(eventCursor)
	if completed {
		if _, err = tx.Exec(ctx, `INSERT INTO workspace_agent_hosted_learning_refs(turn_id,conversation_id,user_id,workspace_id)
SELECT $1,c.id,c.user_id,c.workspace_id FROM workspace_chat_conversations c
WHERE c.id=$2 AND c.conversation_type='assistant_chat' AND c.deleted_at IS NULL
ON CONFLICT (turn_id) DO NOTHING`, turn.ID, turn.ConversationID); err != nil {
			return Lease{}, Event{}, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return Lease{}, Event{}, err
	}
	return Lease{Turn: turn, Job: job}, event, nil
}

func insertPGCompletedAssistantMessage(ctx context.Context, tx pgx.Tx, turn Turn, message *Message) (*Message, error) {
	content, contentErr := contentJSON(*message)
	if contentErr != nil {
		return nil, contentErr
	}
	var deliveredAt time.Time
	err := tx.QueryRow(
		ctx,
		`INSERT INTO workspace_chat_messages(id,conversation_id,role,text,action,created_at,delivered_at,turn_id,content,content_revision) VALUES($1,$2,'assistant',$3,$4,$5,GREATEST(clock_timestamp(),COALESCE((SELECT MAX(delivered_at)+interval '1 microsecond' FROM workspace_chat_messages WHERE conversation_id=$2 AND delivered_at IS NOT NULL),clock_timestamp())),$6,$7,$8) RETURNING delivered_at`,
		message.ID, turn.ConversationID, message.Text, message.Action, message.CreatedAt, turn.ID, content, message.ContentRevision,
	).Scan(&deliveredAt)
	if err != nil {
		return nil, err
	}
	if !turn.SuppressMemoryCapture {
		if _, err = tx.Exec(ctx, `INSERT INTO workspace_agent_memory_evidence_outbox(id,turn_id,user_id,conversation_id,user_text,assistant_text,state,attempts,available_at,created_at,updated_at)
VALUES('memory-evidence-' || $1,$1,$2,$3,'','','pending',0,clock_timestamp(),clock_timestamp(),clock_timestamp())`, turn.ID, turn.UserID, turn.ConversationID); err != nil {
			return nil, err
		}
	}
	deliveredMsg := *message
	deliveredMsg.ConversationID = turn.ConversationID
	deliveredMsg.TurnID = turn.ID
	deliveredMsg.DeliveredAt = &deliveredAt
	if ord := pgMessageCursor(deliveredMsg).Ordinal; ord > 0 {
		deliveredMsg.Ordinal = ord
	}
	return &deliveredMsg, nil
}

func enrichPGRunningEventData(ctx context.Context, tx pgx.Tx, data json.RawMessage, turn Turn) json.RawMessage {
	msg, err := scanMessage(tx.QueryRow(ctx, "SELECT "+messageColumns+" FROM workspace_chat_messages WHERE id=$1 AND conversation_id=$2", turn.MessageID, turn.ConversationID))
	if err != nil {
		return enrichTurnEventData(data, turn, nil, "running")
	}
	return enrichTurnEventData(data, turn, &msg, "running")
}

func prefixed(columns, alias string) string {
	parts := strings.Split(columns, ",")
	for index := range parts {
		parts[index] = alias + "." + strings.TrimSpace(parts[index])
	}
	return strings.Join(parts, ",")
}

func modelInputModalitiesJSON(modalities []string) []byte {
	if len(modalities) == 0 {
		return []byte("[]")
	}
	raw, err := json.Marshal(modalities)
	if err != nil {
		return []byte("[]")
	}
	return raw
}

func validUpdate(update Update) bool {
	switch update.Disposition {
	case Checkpoint:
		return validCleanProgressUpdate(update)
	case Complete:
		return validCleanProgressUpdate(update) && validAssistantMessage(update.AssistantMessage)
	case Retry:
		return !update.RetryAt.IsZero() && update.FailureCode != ""
	case Fail:
		return update.RetryAt.IsZero() && update.FailureCode != ""
	default:
		return false
	}
}

func validCleanProgressUpdate(update Update) bool {
	return update.RetryAt.IsZero() && update.FailureCode == "" && update.FailureMessage == ""
}

func token() (string, error) {
	value := make([]byte, 12)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return hex.EncodeToString(value), nil
}

var _ Repository = (*PostgresRepository)(nil)
