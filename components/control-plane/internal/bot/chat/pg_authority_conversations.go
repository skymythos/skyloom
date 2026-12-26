package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/conversationpg"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	pgAuxKindProposal    = "proposal"
	pgAuxKindIdempotency = "idempotency"
)

// CloudTurnRequest 封装由控制面 PG 权威受理后派发到无状态云端 E2B 沙箱执行的单轮请求。
type CloudTurnRequest struct {
	Conversation  Conversation
	Message       Message
	Turn          Turn
	Prepared      native.RunRequest
	MemberContext string
	OnEvent       func(ctx context.Context, kind EventType, data json.RawMessage)
}

// CloudTurnResult 是无状态云端沙箱完成单轮执行后的最终答复与沙箱元信息。
type CloudTurnResult struct {
	ReplyText string
	SandboxID string
}

// CloudTurnExecutor 将 PG 权威受理的 agent_session 轮次提交到零 SQLite 的云端执行手。
type CloudTurnExecutor interface {
	ExecuteCloudTurn(ctx context.Context, req CloudTurnRequest) (CloudTurnResult, error)
}

func (r *LocalConversationRepository) usePGAuthority() bool {
	if r == nil || r.pgAuthority == nil {
		return false
	}
	return ShouldBypassSandboxWakeCache(r.pgAuthorityLookup)
}

func (r *LocalConversationRepository) getPGConversationBinding(ctx context.Context, user, id string) (Conversation, error) {
	rec, err := r.pgAuthority.GetConversation(ctx, user, id)
	if err != nil {
		return Conversation{}, mapPGAuthorityErr(err)
	}
	if rec.Deleted {
		return Conversation{}, ErrNotFound
	}
	return decodePGConversation(rec), nil
}

func (r *LocalConversationRepository) getPGConversationDetail(ctx context.Context, user, ws, id string) (ConversationDetail, error) {
	conv, err := r.getPGConversationBinding(ctx, user, id)
	if err != nil {
		return ConversationDetail{}, err
	}
	if conv.WorkspaceID != ws {
		return ConversationDetail{}, ErrNotFound
	}
	return loadPGConversationDetail(ctx, r.pgAuthority, conv)
}

type pgPoolProvider interface {
	Pool() *pgxpool.Pool
}

type pgDetailRecords struct {
	msgs         []conversationpg.Message
	turns        []conversationpg.Turn
	events       []conversationpg.Event
	auxProposals []conversationpg.AuxiliaryRecord
}

func loadPGConversationDetail(ctx context.Context, store conversationpg.Store, conv Conversation) (ConversationDetail, error) {
	records, err := fetchPGDetailRecords(ctx, store, conv.UserID, conv.ID)
	if err != nil {
		return ConversationDetail{}, err
	}
	return buildPGConversationDetail(conv, records), nil
}

func fetchPGDetailRecords(ctx context.Context, store conversationpg.Store, userID, convID string) (pgDetailRecords, error) {
	if provider, ok := store.(pgPoolProvider); ok {
		if pool := provider.Pool(); pool != nil {
			return fetchPGDetailRecordsBatch(ctx, pool, store, userID, convID)
		}
	}
	return fetchPGDetailRecordsConcurrent(ctx, store, userID, convID)
}

func fetchPGDetailRecordsConcurrent(ctx context.Context, store conversationpg.Store, userID, convID string) (pgDetailRecords, error) {
	g := safego.NewGroup(ctx, 4)
	var res pgDetailRecords
	g.Go("pg-list-messages", func(callCtx context.Context) error {
		var err error
		res.msgs, err = store.ListMessages(callCtx, userID, convID)
		return err
	})
	g.Go("pg-list-turns", func(callCtx context.Context) error {
		var err error
		res.turns, err = store.ListTurns(callCtx, userID, convID)
		return err
	})
	g.Go("pg-list-events", func(callCtx context.Context) error {
		var err error
		res.events, err = store.ListEvents(callCtx, userID, convID, 0)
		return err
	})
	g.Go("pg-list-proposals", func(callCtx context.Context) error {
		var err error
		res.auxProposals, err = store.ListAuxiliaryByParent(callCtx, userID, pgAuxKindProposal, convID)
		return err
	})
	if err := g.Wait(); err != nil {
		return pgDetailRecords{}, mapPGAuthorityErr(err)
	}
	return res, nil
}

func fetchPGDetailRecordsBatch(
	ctx context.Context,
	pool *pgxpool.Pool,
	store conversationpg.Store,
	userID, convID string,
) (pgDetailRecords, error) {
	batch := &pgx.Batch{}
	batch.Queue(`SELECT user_id, id, conversation_id, ordinal, document, blob_key, created_at FROM ac_messages WHERE user_id = $1 AND conversation_id = $2 ORDER BY ordinal ASC`, userID, convID)
	batch.Queue(`SELECT user_id, id, conversation_id, workspace_id, status, document, updated_at FROM ac_turns WHERE user_id = $1 AND conversation_id = $2 ORDER BY id ASC`, userID, convID)
	batch.Queue(`SELECT user_id, id, conversation_id, turn_id, seq, kind, payload, blob_key, created_at FROM ac_events WHERE user_id = $1 AND conversation_id = $2 AND seq > 0 ORDER BY seq ASC`, userID, convID)
	batch.Queue(`SELECT user_id, workspace_id, table_kind, record_id, parent_id, document, updated_at FROM ac_auxiliary_records WHERE user_id = $1 AND table_kind = $2 AND parent_id = $3 ORDER BY updated_at ASC, record_id ASC`, userID, pgAuxKindProposal, convID)

	results := pool.SendBatch(ctx, batch)
	res, msgBlob, evtBlob, err := readPGDetailBatch(results)
	closeErr := results.Close()
	if err != nil {
		return pgDetailRecords{}, mapPGAuthorityErr(err)
	}
	if closeErr != nil {
		return pgDetailRecords{}, mapPGAuthorityErr(closeErr)
	}
	if msgBlob {
		if res.msgs, err = store.ListMessages(ctx, userID, convID); err != nil {
			return pgDetailRecords{}, mapPGAuthorityErr(err)
		}
	}
	if evtBlob {
		if res.events, err = store.ListEvents(ctx, userID, convID, 0); err != nil {
			return pgDetailRecords{}, mapPGAuthorityErr(err)
		}
	}
	return res, nil
}

func readPGDetailBatch(results pgx.BatchResults) (pgDetailRecords, bool, bool, error) {
	var res pgDetailRecords
	var err error
	msgBlob := false
	res.msgs, err = scanBatchRows(results, func(rows pgx.Rows) (conversationpg.Message, error) {
		var m conversationpg.Message
		scanErr := rows.Scan(&m.UserID, &m.ID, &m.ConversationID, &m.Ordinal, &m.Document, &m.BlobKey, &m.CreatedAt)
		if scanErr == nil && strings.TrimSpace(m.BlobKey) != "" {
			msgBlob = true
		}
		return m, scanErr
	})
	if err != nil {
		return res, false, false, err
	}
	res.turns, err = scanBatchRows(results, func(rows pgx.Rows) (conversationpg.Turn, error) {
		var t conversationpg.Turn
		return t, rows.Scan(&t.UserID, &t.ID, &t.ConversationID, &t.WorkspaceID, &t.Status, &t.Document, &t.UpdatedAt)
	})
	if err != nil {
		return res, false, false, err
	}
	evtBlob := false
	res.events, err = scanBatchRows(results, func(rows pgx.Rows) (conversationpg.Event, error) {
		var ev conversationpg.Event
		scanErr := rows.Scan(&ev.UserID, &ev.ID, &ev.ConversationID, &ev.TurnID, &ev.Seq, &ev.Kind, &ev.Payload, &ev.BlobKey, &ev.CreatedAt)
		if scanErr == nil && strings.TrimSpace(ev.BlobKey) != "" {
			evtBlob = true
		}
		return ev, scanErr
	})
	if err != nil {
		return res, false, false, err
	}
	res.auxProposals, err = scanBatchRows(results, func(rows pgx.Rows) (conversationpg.AuxiliaryRecord, error) {
		var rec conversationpg.AuxiliaryRecord
		return rec, rows.Scan(&rec.UserID, &rec.WorkspaceID, &rec.TableKind, &rec.RecordID, &rec.ParentID, &rec.Document, &rec.UpdatedAt)
	})
	return res, msgBlob, evtBlob, err
}

func scanBatchRows[T any](results pgx.BatchResults, scan func(pgx.Rows) (T, error)) ([]T, error) {
	rows, err := results.Query()
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []T
	for rows.Next() {
		item, scanErr := scan(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func buildPGConversationDetail(conv Conversation, records pgDetailRecords) ConversationDetail {
	msgs := make([]Message, 0, len(records.msgs))
	for _, m := range records.msgs {
		msgs = append(msgs, decodePGMessage(m))
	}
	turns := make([]Turn, 0, len(records.turns))
	var stats pgDetailTurnStats
	for _, t := range records.turns {
		decoded := decodePGTurn(t)
		classifyPGTurnForDetail(t, decoded, &stats)
		turns = append(turns, decoded)
	}
	events := make([]Event, 0, len(records.events))
	for _, ev := range records.events {
		events = append(events, decodePGEvent(ev))
	}
	proposals := make([]ActionProposal, 0, len(records.auxProposals))
	for _, rec := range records.auxProposals {
		var p ActionProposal
		if json.Unmarshal(rec.Document, &p) == nil && p.ID != "" {
			proposals = append(proposals, p)
		}
	}
	applyPGConversationDetailStatus(&conv, stats, proposals)
	conv.StickyRecipient = deriveConversationStickyRecipient(msgs)
	return ConversationDetail{Conversation: conv, Messages: msgs, Turns: turns, Events: events, Proposals: proposals}
}

func (r *LocalConversationRepository) preparePGConversation(ctx context.Context, conv Conversation) (Conversation, error) {
	now := time.Now().UTC()
	if conv.CreatedAt.IsZero() {
		conv.CreatedAt = now
	}
	if conv.UpdatedAt.IsZero() {
		conv.UpdatedAt = now
	}
	if conv.ActionMode == "" {
		conv.ActionMode = ActionModeAutomatic
	}
	if conv.ActionModeRevision == 0 {
		conv.ActionModeRevision = 1
	}
	if err := upsertPGConversation(ctx, r.pgAuthority, conv, false); err != nil {
		return Conversation{}, err
	}
	return conv, nil
}

func (r *LocalConversationRepository) renamePGConversation(ctx context.Context, user, ws, id, title string, now time.Time) (Conversation, error) {
	conv, err := r.getPGConversationBinding(ctx, user, id)
	if err != nil {
		return Conversation{}, err
	}
	if conv.WorkspaceID != ws {
		return Conversation{}, ErrNotFound
	}
	conv.Title = title
	conv.UpdatedAt = utcTimeOrNow(now)
	if err := upsertPGConversation(ctx, r.pgAuthority, conv, false); err != nil {
		return Conversation{}, err
	}
	return conv, nil
}

func (r *LocalConversationRepository) deletePGConversation(ctx context.Context, user, ws, id string, now time.Time) error {
	conv, err := r.getPGConversationBinding(ctx, user, id)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if conv.WorkspaceID != ws {
		return ErrNotFound
	}
	conv.UpdatedAt = utcTimeOrNow(now)
	r.cancelPGConversationCloudTurns(id)
	return upsertPGConversation(ctx, r.pgAuthority, conv, true)
}

func (r *LocalConversationRepository) updatePGActionMode(ctx context.Context, user, ws, id string, mode ActionMode, revision uint64) (Conversation, error) {
	conv, err := r.getPGConversationBinding(ctx, user, id)
	if err != nil {
		return Conversation{}, err
	}
	if conv.WorkspaceID != ws {
		return Conversation{}, ErrNotFound
	}
	if revision != 0 && conv.ActionModeRevision != revision {
		return Conversation{}, ErrConflict
	}
	conv.ActionMode = mode
	conv.ActionModeRevision++
	conv.UpdatedAt = time.Now().UTC()
	if err := upsertPGConversation(ctx, r.pgAuthority, conv, false); err != nil {
		return Conversation{}, err
	}
	return conv, nil
}

func (r *LocalConversationRepository) findPGAcceptance(ctx context.Context, ws, user, key string) (Acceptance, error) {
	if strings.TrimSpace(key) == "" {
		return Acceptance{}, ErrNotFound
	}
	rec, err := r.pgAuthority.GetAuxiliary(ctx, user, pgAuxKindIdempotency, ws+":"+key)
	if err != nil {
		return Acceptance{}, mapPGAuthorityErr(err)
	}
	var accepted Acceptance
	if err := json.Unmarshal(rec.Document, &accepted); err != nil {
		return Acceptance{}, ErrNotFound
	}
	return accepted, nil
}

func (r *LocalConversationRepository) acceptPGConversation(ctx context.Context, q AcceptRequest) (Acceptance, error) {
	if existing, err := r.findPGAcceptance(ctx, q.Conversation.WorkspaceID, q.Conversation.UserID, q.Job.IdempotencyKey); err == nil {
		return existing, nil
	}
	prepared, err := r.preparePGRequest(ctx, q)
	if err != nil {
		return Acceptance{}, err
	}
	conv, msg, turn, acceptedEvent, err := r.persistPGAcceptedTurn(ctx, q)
	if err != nil {
		return Acceptance{}, err
	}
	accepted := Acceptance{
		Conversation: conv,
		Message:      msg,
		Turn:         turn,
		Job:          q.Job,
		Events:       []Event{acceptedEvent},
	}
	r.savePGIdempotency(ctx, q.Conversation.WorkspaceID, q.Conversation.UserID, q.Job.IdempotencyKey, accepted)
	if r.cloudExecutor != nil {
		r.launchCloudTurn(context.WithoutCancel(ctx), conv, msg, turn, prepared)
	}
	return accepted, nil
}

func (r *LocalConversationRepository) preparePGRequest(ctx context.Context, q AcceptRequest) (native.RunRequest, error) {
	if r.prepare == nil {
		return native.RunRequest{}, ErrAgentServerUnavailable
	}
	return r.prepare(ctx, q)
}

func (r *LocalConversationRepository) persistPGAcceptedTurn(
	ctx context.Context,
	q AcceptRequest,
) (Conversation, Message, Turn, Event, error) {
	now := time.Now().UTC()
	conv := normalizePGConversationForAccept(q, now)
	if err := upsertPGConversation(ctx, r.pgAuthority, conv, false); err != nil {
		return Conversation{}, Message{}, Turn{}, Event{}, err
	}
	turn := normalizePGTurnForAccept(q.Turn, now)
	if err := r.admitPGTurn(ctx, conv, turn, now); err != nil {
		return Conversation{}, Message{}, Turn{}, Event{}, err
	}
	msg, err := r.appendPGMessage(ctx, conv, q.Message, now)
	if err != nil {
		return Conversation{}, Message{}, Turn{}, Event{}, err
	}
	acceptedEvent, err := r.appendPGEvent(ctx, conv.UserID, conv.ID, normalizePGInitialEvent(q.InitialEvent, turn.ID, now))
	if err != nil {
		return Conversation{}, Message{}, Turn{}, Event{}, err
	}
	return conv, msg, turn, acceptedEvent, nil
}

func (r *LocalConversationRepository) admitPGTurn(ctx context.Context, conv Conversation, turn Turn, now time.Time) error {
	turnDoc, err := json.Marshal(turn)
	if err != nil {
		return err
	}
	return mapPGAuthorityErr(r.pgAuthority.AdmitTurn(ctx, conversationpg.Turn{
		UserID: conv.UserID, ID: turn.ID, ConversationID: conv.ID,
		WorkspaceID: conv.WorkspaceID, Status: string(turn.Status), Document: turnDoc, UpdatedAt: now,
	}))
}

func normalizePGTurnForAccept(turn Turn, now time.Time) Turn {
	if turn.Status == "" {
		turn.Status = TurnQueued
	}
	if turn.Revision == 0 {
		turn.Revision = 1
	}
	if turn.CreatedAt.IsZero() {
		turn.CreatedAt = now
	}
	turn.UpdatedAt = now
	return turn
}

func normalizePGInitialEvent(initial Event, turnID string, now time.Time) Event {
	if initial.Type == "" {
		initial.Type = EventTurnAccepted
	}
	initial.TurnID = turnID
	if initial.OccurredAt.IsZero() {
		initial.OccurredAt = now
	}
	return initial
}

func (r *LocalConversationRepository) appendPGMessage(ctx context.Context, conv Conversation, msg Message, now time.Time) (Message, error) {
	existing, err := r.pgAuthority.ListMessages(ctx, conv.UserID, conv.ID)
	if err != nil {
		return Message{}, mapPGAuthorityErr(err)
	}
	ordinal := nextPGMessageOrdinal(existing)
	msg.Ordinal = ordinal
	if msg.ConversationID == "" {
		msg.ConversationID = conv.ID
	}
	if msg.CreatedAt.IsZero() {
		msg.CreatedAt = now
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		return Message{}, err
	}
	err = r.pgAuthority.UpsertMessage(ctx, conversationpg.Message{
		UserID: conv.UserID, ID: msg.ID, ConversationID: conv.ID,
		Ordinal: ordinal, Document: raw, CreatedAt: msg.CreatedAt,
	})
	return msg, mapPGAuthorityErr(err)
}

func (r *LocalConversationRepository) forkPGConversation(ctx context.Context, child Conversation, messages []Message) (Conversation, error) {
	parent, err := r.getPGConversationBinding(ctx, child.UserID, child.ParentConversationID)
	if err != nil {
		return Conversation{}, err
	}
	if parent.WorkspaceID != child.WorkspaceID {
		return Conversation{}, ErrNotFound
	}
	if existing, lookupErr := r.getPGConversationBinding(ctx, child.UserID, child.ID); lookupErr == nil {
		if existing.ParentConversationID != child.ParentConversationID || existing.ParentMessageID != child.ParentMessageID {
			return Conversation{}, ErrIdempotencyConflict
		}
		return existing, nil
	} else if !errors.Is(lookupErr, ErrNotFound) {
		return Conversation{}, lookupErr
	}
	now := utcTimeOrNow(child.CreatedAt)
	child.RunningTurnCount = 0
	child.LastTurnStatus = ""
	child.ExecutionState = ""
	if err := upsertPGConversation(ctx, r.pgAuthority, child, false); err != nil {
		return Conversation{}, err
	}
	for _, msg := range messages {
		msg.ConversationID = child.ID
		if _, err := r.appendPGMessage(ctx, child, msg, now); err != nil {
			return Conversation{}, err
		}
	}
	return child, nil
}

func (r *LocalConversationRepository) launchCloudTurn(parentCtx context.Context, conv Conversation, msg Message, turn Turn, prepared native.RunRequest) {
	ctx, cancel := context.WithCancel(parentCtx)
	r.cloudActive.Store(turn.ID, activeCloudTurn{conversationID: conv.ID, cancel: cancel})
	go safego.Run("pg-cloud-turn", func() {
		defer cancel()
		defer r.cloudActive.Delete(turn.ID)
		r.executeCloudTurnLifecycle(ctx, conv, msg, turn, prepared)
	})
}
