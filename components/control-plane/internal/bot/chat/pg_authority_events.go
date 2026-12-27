package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/conversationpg"
	chatcontentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	pgHubIdleReleaseDelay = 30 * time.Second
	pgHubBackoffBase      = 100 * time.Millisecond
	pgHubBackoffMax       = 5 * time.Second
	pgHubFallbackInterval = 5 * time.Second
	pgPollMinInterval     = 500 * time.Millisecond
	pgPollMaxInterval     = 1500 * time.Millisecond
	pgPollStepInterval    = 500 * time.Millisecond
)

type pgListenConn interface {
	WaitForNotification(ctx context.Context) (string, error)
	Close(ctx context.Context, clean bool)
}

type poolPGListenConn struct {
	conn *pgxpool.Conn
}

func (c poolPGListenConn) WaitForNotification(ctx context.Context) (string, error) {
	notice, err := c.conn.Conn().WaitForNotification(ctx)
	if err != nil {
		return "", err
	}
	if notice == nil {
		return "", nil
	}
	return notice.Payload, nil
}

func (c poolPGListenConn) Close(ctx context.Context, clean bool) {
	if c.conn == nil {
		return
	}
	baseCtx := context.WithoutCancel(ctx)
	if clean {
		unlistenCtx, cancel := context.WithTimeout(baseCtx, time.Second)
		_, _ = c.conn.Exec(unlistenCtx, "UNLISTEN "+conversationpg.EventNotifyChannel)
		cancel()
	} else {
		closeCtx, cancel := context.WithTimeout(baseCtx, time.Second)
		_ = c.conn.Conn().Close(closeCtx)
		cancel()
	}
	c.conn.Release()
}

type pgEventHub struct {
	mu          sync.Mutex
	subs        map[string]map[uint64]chan struct{}
	nextSubID   uint64
	running     bool
	closed      bool
	loopCancel  context.CancelFunc
	idleTimer   *time.Timer
	idleDelay   time.Duration
	backoffBase time.Duration
	backoffMax  time.Duration
	connect     func(ctx context.Context) (pgListenConn, error)
}

func newPGEventHub(pool *pgxpool.Pool) *pgEventHub {
	return newPGEventHubWithConnect(func(ctx context.Context) (pgListenConn, error) {
		conn, err := pool.Acquire(ctx)
		if err != nil {
			return nil, err
		}
		if _, err := conn.Exec(ctx, "LISTEN "+conversationpg.EventNotifyChannel); err != nil {
			poolPGListenConn{conn: conn}.Close(ctx, false)
			return nil, err
		}
		return poolPGListenConn{conn: conn}, nil
	})
}

func newPGEventHubWithConnect(connect func(ctx context.Context) (pgListenConn, error)) *pgEventHub {
	return &pgEventHub{
		subs:        make(map[string]map[uint64]chan struct{}),
		idleDelay:   pgHubIdleReleaseDelay,
		backoffBase: pgHubBackoffBase,
		backoffMax:  pgHubBackoffMax,
		connect:     connect,
	}
}

func (h *pgEventHub) subscribe(ctx context.Context, convID string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return ch, func() {}
	}
	h.nextSubID++
	id := h.nextSubID
	group := h.subs[convID]
	if group == nil {
		group = make(map[uint64]chan struct{})
		h.subs[convID] = group
	}
	group[id] = ch
	if h.idleTimer != nil {
		h.idleTimer.Stop()
		h.idleTimer = nil
	}
	if !h.running {
		h.running = true
		go safego.Run("pgEventHub.runLoop", func() { h.runLoop(context.WithoutCancel(ctx)) })
	}
	h.mu.Unlock()

	var once sync.Once
	return ch, func() { once.Do(func() { h.unsubscribe(convID, id) }) }
}

func (h *pgEventHub) unsubscribe(convID string, id uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	group := h.subs[convID]
	if group != nil {
		delete(group, id)
		if len(group) == 0 {
			delete(h.subs, convID)
		}
	}
	if len(h.subs) == 0 && h.running && !h.closed && h.idleTimer == nil {
		h.idleTimer = time.AfterFunc(h.idleDelay, h.onIdleTimeout)
	}
}

func (h *pgEventHub) onIdleTimeout() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.subs) > 0 || !h.running {
		h.idleTimer = nil
		return
	}
	h.idleTimer = nil
	if h.loopCancel != nil {
		h.loopCancel()
		h.loopCancel = nil
	}
}

func (h *pgEventHub) close() {
	h.mu.Lock()
	h.closed = true
	if h.idleTimer != nil {
		h.idleTimer.Stop()
		h.idleTimer = nil
	}
	if h.loopCancel != nil {
		h.loopCancel()
		h.loopCancel = nil
	}
	h.mu.Unlock()
}

func (h *pgEventHub) runLoop(baseCtx context.Context) {
	backoff := h.backoffBase
	for {
		ctx, ok := h.nextLoopContext(baseCtx)
		if !ok {
			return
		}
		conn, err := h.connect(ctx)
		if err != nil {
			if ctx.Err() != nil {
				continue
			}
			sleepBackoff(ctx, backoff)
			backoff = min(backoff*2, h.backoffMax)
			continue
		}
		backoff = h.backoffBase
		h.broadcastAll()
		clean := h.listenUntilError(ctx, conn)
		conn.Close(baseCtx, clean)
		if ctx.Err() == nil {
			sleepBackoff(ctx, backoff)
			backoff = min(backoff*2, h.backoffMax)
		}
	}
}

func (h *pgEventHub) nextLoopContext(baseCtx context.Context) (context.Context, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || len(h.subs) == 0 {
		h.running = false
		h.loopCancel = nil
		return nil, false
	}
	ctx, cancel := context.WithCancel(baseCtx)
	h.loopCancel = cancel
	return ctx, true
}

func (h *pgEventHub) listenUntilError(ctx context.Context, conn pgListenConn) bool {
	for ctx.Err() == nil {
		payload, err := conn.WaitForNotification(ctx)
		if err != nil {
			return ctx.Err() != nil && errors.Is(err, context.Canceled)
		}
		h.dispatch(payload)
	}
	return true
}

func (h *pgEventHub) dispatch(payload string) {
	convID := extractPGNotifyConversationID(payload)
	if convID == "" {
		h.broadcastAll()
		return
	}
	h.mu.Lock()
	for _, ch := range h.subs[convID] {
		signalChannel(ch)
	}
	h.mu.Unlock()
}

func (h *pgEventHub) broadcastAll() {
	h.mu.Lock()
	for _, group := range h.subs {
		for _, ch := range group {
			signalChannel(ch)
		}
	}
	h.mu.Unlock()
}

func signalChannel(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func extractPGNotifyConversationID(payload string) string {
	trimmed := strings.TrimSpace(payload)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "{") {
		var msg struct {
			ConversationID      string `json:"conversation_id"`
			ConversationIDCamel string `json:"conversationId"`
		}
		if json.Unmarshal([]byte(trimmed), &msg) == nil {
			if id := strings.TrimSpace(msg.ConversationID); id != "" {
				return id
			}
			return strings.TrimSpace(msg.ConversationIDCamel)
		}
	}
	return trimmed
}

func sleepBackoff(ctx context.Context, d time.Duration) {
	if d <= 0 {
		return
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

func (r *LocalConversationRepository) ensurePGEventHub() *pgEventHub {
	if r == nil {
		return nil
	}
	r.pgHubOnce.Do(func() {
		if r.pgHub == nil && r.pgPool != nil {
			r.pgHub = newPGEventHub(r.pgPool)
		}
	})
	return r.pgHub
}

func (r *LocalConversationRepository) appendPGEvent(ctx context.Context, user, convID string, ev Event) (Event, error) {
	evID, err := newID("chat-event-")
	if err != nil {
		evID = fmt.Sprintf("chat-event-%d", time.Now().UnixNano())
	}
	if ev.OccurredAt.IsZero() {
		ev.OccurredAt = time.Now().UTC()
	}
	payload, err := json.Marshal(ev)
	if err != nil {
		return Event{}, err
	}
	stored, err := r.pgAuthority.AppendEventSequenced(ctx, conversationpg.Event{
		UserID: user, ID: evID, ConversationID: convID, TurnID: ev.TurnID,
		Seq: clampUint64ToInt64(ev.Cursor), Kind: string(ev.Type), Payload: payload, CreatedAt: ev.OccurredAt,
	})
	if err != nil {
		return Event{}, mapPGAuthorityErr(err)
	}
	ev.Cursor = uint64(max(stored.Seq, 0))
	r.syncPGTurnPermissionStatus(ctx, user, convID, ev.TurnID, ev)
	return ev, nil
}
func clampUint64ToInt64(v uint64) int64 {
	if v > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(v)
}

func (r *LocalConversationRepository) subscribePGEvents(ctx context.Context, user, ws, convID string, after uint64) (EventSubscription, error) {
	conv, err := r.getPGConversationBinding(ctx, user, convID)
	if err != nil {
		return EventSubscription{}, err
	}
	if conv.WorkspaceID != ws {
		return EventSubscription{}, ErrNotFound
	}
	var sigCh <-chan struct{}
	var unsub func()
	if hub := r.ensurePGEventHub(); hub != nil {
		sigCh, unsub = hub.subscribe(ctx, convID)
	}
	afterSeq := clampUint64ToInt64(after)
	rawBacklog, err := r.pgAuthority.ListEvents(ctx, user, convID, afterSeq)
	if err != nil {
		if unsub != nil {
			unsub()
		}
		return EventSubscription{}, mapPGAuthorityErr(err)
	}
	backlog := make([]Event, 0, len(rawBacklog))
	cursor := afterSeq
	for _, raw := range rawBacklog {
		ev := decodePGEvent(raw)
		backlog = append(backlog, ev)
		if raw.Seq > cursor {
			cursor = raw.Seq
		}
	}
	ch := make(chan Event, 32)
	go safego.Run("bot.chat.streamPGEvents", func() { r.streamPGEvents(ctx, ch, user, convID, cursor, sigCh, unsub) })
	return EventSubscription{ID: convID, Backlog: backlog, Events: ch}, nil
}

func (r *LocalConversationRepository) streamPGEvents(
	ctx context.Context,
	ch chan<- Event,
	user, convID string,
	cursor int64,
	sigCh <-chan struct{},
	unsub func(),
) {
	defer close(ch)
	if unsub != nil {
		defer unsub()
	}
	if sigCh != nil {
		r.streamPGEventsWithHub(ctx, ch, user, convID, cursor, sigCh)
		return
	}
	r.streamPGEventsPolling(ctx, ch, user, convID, cursor)
}

func (r *LocalConversationRepository) streamPGEventsWithHub(
	ctx context.Context,
	ch chan<- Event,
	user, convID string,
	cursor int64,
	sigCh <-chan struct{},
) {
	timer := time.NewTimer(pgHubFallbackInterval)
	defer timer.Stop()
	for ctx.Err() == nil {
		var ok bool
		cursor, ok = r.drainPGEvents(ctx, ch, user, convID, cursor)
		if !ok {
			return
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(pgHubFallbackInterval)
		select {
		case <-ctx.Done():
			return
		case <-sigCh:
		case <-timer.C:
		}
	}
}

func (r *LocalConversationRepository) streamPGEventsPolling(ctx context.Context, ch chan<- Event, user, convID string, cursor int64) {
	interval := pgPollMinInterval
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for ctx.Err() == nil {
		nextCursor, ok := r.drainPGEvents(ctx, ch, user, convID, cursor)
		if !ok {
			return
		}
		if nextCursor > cursor {
			interval = pgPollMinInterval
		} else {
			interval = min(interval+pgPollStepInterval, pgPollMaxInterval)
		}
		cursor = nextCursor
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		timer.Reset(interval)
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}

func (r *LocalConversationRepository) drainPGEvents(ctx context.Context, ch chan<- Event, user, convID string, cursor int64) (int64, bool) {
	batch, err := r.pgAuthority.ListEvents(ctx, user, convID, cursor)
	if err != nil {
		return cursor, ctx.Err() == nil
	}
	for _, raw := range batch {
		ev := decodePGEvent(raw)
		select {
		case ch <- ev:
			if raw.Seq > cursor {
				cursor = raw.Seq
			}
		case <-ctx.Done():
			return cursor, false
		}
	}
	return cursor, true
}

func decodePGConversation(rec conversationpg.Conversation) Conversation {
	var conv Conversation
	_ = json.Unmarshal(rec.Document, &conv)
	fillPGConversationDefaults(&conv, rec)
	return conv
}

func decodePGMessage(rec conversationpg.Message) Message {
	var msg Message
	_ = json.Unmarshal(rec.Document, &msg)
	if msg.ID == "" {
		msg.ID = rec.ID
	}
	if msg.Ordinal == 0 && rec.Ordinal > 0 {
		msg.Ordinal = rec.Ordinal
	}
	if msg.ConversationID == "" {
		msg.ConversationID = rec.ConversationID
	}
	if msg.Text == "" {
		var legacy struct {
			Body string `json:"body"`
		}
		if json.Unmarshal(rec.Document, &legacy) == nil && legacy.Body != "" {
			msg.Text = legacy.Body
		}
	}
	if msg.Role == "" {
		msg.Role = "user"
	}
	if len(msg.Content) == 0 && msg.Text != "" {
		msg.Content = []chatcontentv1.Part{{Type: "text", Text: msg.Text}}
	}
	if msg.CreatedAt.IsZero() {
		msg.CreatedAt = rec.CreatedAt
	}
	return msg
}

func decodePGTurn(rec conversationpg.Turn) Turn {
	var turn Turn
	_ = json.Unmarshal(rec.Document, &turn)
	if turn.ID == "" {
		turn.ID = rec.ID
	}
	if turn.UserID == "" {
		turn.UserID = rec.UserID
	}
	if turn.ConversationID == "" {
		turn.ConversationID = rec.ConversationID
	}
	if turn.WorkspaceID == "" {
		turn.WorkspaceID = rec.WorkspaceID
	}
	if rec.Status != "" {
		turn.Status = normalizePGTurnStatus(rec.Status)
	}
	if turn.UpdatedAt.IsZero() {
		turn.UpdatedAt = rec.UpdatedAt
	}
	if turn.CreatedAt.IsZero() {
		turn.CreatedAt = turn.UpdatedAt
	}
	return turn
}

func normalizePGTurnStatus(status string) TurnStatus {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed", "succeeded":
		return TurnSucceeded
	case "failed", "error":
		return TurnFailed
	case "canceled", "cancelled":
		return TurnCanceled
	case "yielded":
		return TurnYielded
	case "running":
		return TurnRunning
	default:
		return TurnQueued
	}
}

func decodePGEvent(rec conversationpg.Event) Event {
	var ev Event
	if len(rec.Payload) > 0 && json.Unmarshal(rec.Payload, &ev) == nil && ev.Type != "" {
		if ev.Cursor == 0 && rec.Seq > 0 {
			ev.Cursor = uint64(rec.Seq)
		}
		if ev.TurnID == "" {
			ev.TurnID = rec.TurnID
		}
		if ev.OccurredAt.IsZero() {
			ev.OccurredAt = rec.CreatedAt
		}
		return ev
	}
	return Event{Cursor: uint64(max(rec.Seq, 0)), TurnID: rec.TurnID, Type: EventType(rec.Kind), Data: rec.Payload, OccurredAt: rec.CreatedAt}
}

func (r *LocalConversationRepository) createPGProposal(ctx context.Context, p ActionProposal) (ActionProposal, error) {
	if p.Revision == 0 {
		p.Revision = 1
	}
	if err := savePGProposal(ctx, r.pgAuthority, p); err != nil {
		return ActionProposal{}, err
	}
	return p, nil
}

func (r *LocalConversationRepository) getPGProposal(ctx context.Context, user, ws, id string) (ActionProposal, error) {
	rec, err := r.pgAuthority.GetAuxiliary(ctx, user, pgAuxKindProposal, id)
	if err != nil {
		return ActionProposal{}, mapPGAuthorityErr(err)
	}
	if ws != "" && rec.WorkspaceID != ws {
		return ActionProposal{}, ErrNotFound
	}
	var p ActionProposal
	if err := json.Unmarshal(rec.Document, &p); err != nil {
		return ActionProposal{}, ErrNotFound
	}
	return p, nil
}

func (r *LocalConversationRepository) decidePGProposal(
	ctx context.Context,
	user, ws, id string,
	decision ProposalDecision,
	revision uint64,
	key string,
	now time.Time,
) (ActionProposal, bool, error) {
	p, err := r.getPGProposal(ctx, user, ws, id)
	if err != nil {
		return ActionProposal{}, false, err
	}
	if p.DecisionKey != "" && p.DecisionKey == key {
		return p, false, nil
	}
	if p.Status != ProposalPending || (revision != 0 && p.Revision != revision) {
		return ActionProposal{}, false, ErrConflict
	}
	ts := utcTimeOrNow(now)
	p.Decision = decision
	p.DecisionKey = key
	p.DecidedAt = &ts
	p.UpdatedAt = ts
	p.Revision++
	if decision == ProposalApprove {
		p.Status = ProposalApproved
	} else {
		p.Status = ProposalRejected
	}
	if err := savePGProposal(ctx, r.pgAuthority, p); err != nil {
		return ActionProposal{}, false, err
	}
	return p, true, nil
}

func (r *LocalConversationRepository) completePGProposal(ctx context.Context, user, id, key string, result ActionResult, now time.Time) (ActionProposal, error) {
	p, err := r.getPGProposal(ctx, user, "", id)
	if err != nil {
		return ActionProposal{}, err
	}
	if p.Status == ProposalApplied && p.DecisionKey == key {
		return p, nil
	}
	ts := utcTimeOrNow(now)
	p.Status = ProposalApplied
	p.Result = &result
	p.AppliedAt = &ts
	p.UpdatedAt = ts
	p.Revision++
	if err := savePGProposal(ctx, r.pgAuthority, p); err != nil {
		return ActionProposal{}, err
	}
	return p, nil
}

func savePGProposal(ctx context.Context, store conversationpg.Store, p ActionProposal) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return mapPGAuthorityErr(store.UpsertAuxiliary(ctx, conversationpg.AuxiliaryRecord{
		UserID: p.UserID, WorkspaceID: p.WorkspaceID, TableKind: pgAuxKindProposal,
		RecordID: p.ID, ParentID: p.ConversationID, Document: raw, UpdatedAt: utcTimeOrNow(p.UpdatedAt),
	}))
}
