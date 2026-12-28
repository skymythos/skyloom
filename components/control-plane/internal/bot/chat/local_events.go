package workspaceagent

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

type localEventFetcher func(uint64, bool) ([]Event, error)

// subscribeLocalEvents 每次会话流建连重新探测能力，不把旧 runtime 的结果带到新代次。
// 合法 state.snapshot 已通过 transport 的当前 generation 校验 → 使用 events.watch；
// 只有明确 invalid/unsupported 才保留旧 events 轮询。不可用、撤权、NotFound 直接返回错误。
func (r *LocalConversationRepository) subscribeLocalEvents(ctx context.Context, user, workspace, conversation string, after uint64) (EventSubscription, error) {
	_, probeErr := r.WatchLocalStateChanges(ctx, user, workspace, nil)
	if probeErr != nil && !errors.Is(probeErr, ErrInvalid) {
		return EventSubscription{}, probeErr
	}
	watch := probeErr == nil
	fetch := func(cursor uint64, wait bool) ([]Event, error) {
		operation := "events"
		if wait {
			operation = api.OperationEventsWatch
		}
		var batch []Event
		err := r.call(ctx, user, api.Request{Operation: operation, WorkspaceID: workspace, ConversationID: conversation, AfterCursor: cursor, Limit: 256}, &batch)
		return batch, err
	}
	backlog, err := fetch(after, false)
	if err != nil {
		return EventSubscription{}, err
	}
	if len(backlog) > 0 {
		after = backlog[len(backlog)-1].Cursor
	}
	channel := make(chan Event)
	go safego.Run("chat.stream_local_events", func() { streamLocalEvents(ctx, channel, after, watch, fetch) })
	return EventSubscription{ID: conversation, Backlog: backlog, Events: channel}, nil
}

func streamLocalEvents(ctx context.Context, channel chan<- Event, cursor uint64, watch bool, fetch localEventFetcher) {
	defer close(channel)
	for ctx.Err() == nil {
		batch, err := fetch(cursor, watch)
		if err != nil {
			return
		}
		cursor, err = publishLocalEventPage(ctx, channel, cursor, batch)
		if err != nil {
			return
		}
		if !watch && len(batch) < 256 && !waitLegacyLocalEvents(ctx) {
			return
		}
	}
}

func publishLocalEventPage(ctx context.Context, channel chan<- Event, cursor uint64, batch []Event) (uint64, error) {
	for _, event := range batch {
		select {
		case channel <- event:
			cursor = event.Cursor
		case <-ctx.Done():
			return cursor, ctx.Err()
		}
	}
	return cursor, nil
}

// 只有明确缺少新协议的旧 runtime 使用原有300ms兼容节奏；新 runtime 不调用此方法。
func waitLegacyLocalEvents(ctx context.Context) bool {
	timer := time.NewTimer(300 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

type admissionReadScopeKey struct{}

type admissionReadScope struct {
	mu          sync.Mutex
	invalidated bool
	bindings    map[string]Conversation
	states      map[string]ConversationDetail
}

func withSubmitTurnScopes(ctx context.Context) (context.Context, func()) {
	ctx, closeRuntimeScope := conversationworkspace.WithRequestScope(ctx)
	ctx, closeAdmissionScope := withAdmissionReadScope(ctx)
	return ctx, func() {
		closeAdmissionScope()
		closeRuntimeScope()
	}
}

func withAdmissionReadScope(ctx context.Context) (context.Context, func()) {
	if ctx == nil {
		return nil, func() {}
	}
	if existing, ok := ctx.Value(admissionReadScopeKey{}).(*admissionReadScope); ok && existing != nil {
		return ctx, func() {}
	}
	scope := &admissionReadScope{
		bindings: make(map[string]Conversation, 2),
		states:   make(map[string]ConversationDetail, 2),
	}
	return context.WithValue(ctx, admissionReadScopeKey{}, scope), scope.invalidate
}

func (s *admissionReadScope) invalidate() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.invalidated = true
	clear(s.bindings)
	clear(s.states)
	s.mu.Unlock()
}

func invalidateAdmissionReadScope(ctx context.Context) {
	if ctx == nil {
		return
	}
	if scope, ok := ctx.Value(admissionReadScopeKey{}).(*admissionReadScope); ok {
		scope.invalidate()
	}
}

func lookupAdmissionBinding(ctx context.Context, user, conversationID string) (Conversation, bool) {
	if ctx == nil || user == "" || conversationID == "" {
		return Conversation{}, false
	}
	scope, ok := ctx.Value(admissionReadScopeKey{}).(*admissionReadScope)
	if !ok || scope == nil {
		return Conversation{}, false
	}
	key := user + "\x00" + conversationID
	scope.mu.Lock()
	defer scope.mu.Unlock()
	if scope.invalidated {
		return Conversation{}, false
	}
	conv, exists := scope.bindings[key]
	if !exists {
		return Conversation{}, false
	}
	return cloneAdmissionConversation(conv), true
}

func storeAdmissionBinding(ctx context.Context, user, conversationID string, conv Conversation) {
	if ctx == nil || user == "" || conversationID == "" {
		return
	}
	scope, ok := ctx.Value(admissionReadScopeKey{}).(*admissionReadScope)
	if !ok || scope == nil {
		return
	}
	key := user + "\x00" + conversationID
	scope.mu.Lock()
	if !scope.invalidated {
		scope.bindings[key] = cloneAdmissionConversation(conv)
	}
	scope.mu.Unlock()
}

func lookupAdmissionState(ctx context.Context, user, workspaceID, conversationID string) (ConversationDetail, bool) {
	if ctx == nil || user == "" || workspaceID == "" || conversationID == "" {
		return ConversationDetail{}, false
	}
	scope, ok := ctx.Value(admissionReadScopeKey{}).(*admissionReadScope)
	if !ok || scope == nil {
		return ConversationDetail{}, false
	}
	key := user + "\x00" + workspaceID + "\x00" + conversationID
	scope.mu.Lock()
	defer scope.mu.Unlock()
	if scope.invalidated {
		return ConversationDetail{}, false
	}
	detail, exists := scope.states[key]
	if !exists {
		return ConversationDetail{}, false
	}
	return cloneAdmissionStateDetail(detail), true
}

func storeAdmissionState(ctx context.Context, user, workspaceID, conversationID string, detail ConversationDetail) {
	if ctx == nil || user == "" || workspaceID == "" || conversationID == "" {
		return
	}
	scope, ok := ctx.Value(admissionReadScopeKey{}).(*admissionReadScope)
	if !ok || scope == nil {
		return
	}
	key := user + "\x00" + workspaceID + "\x00" + conversationID
	scope.mu.Lock()
	if !scope.invalidated {
		scope.states[key] = cloneAdmissionStateDetail(detail)
	}
	scope.mu.Unlock()
}

func cloneAdmissionConversation(in Conversation) Conversation {
	in.Repositories = slices.Clone(in.Repositories)
	in.LocalDirectories = slices.Clone(in.LocalDirectories)
	in.AssistantFeatures = slices.Clone(in.AssistantFeatures)
	in.ContextStartAt = cloneLocalTimePtr(in.ContextStartAt)
	if in.StickyRecipient != nil {
		recipient := *in.StickyRecipient
		in.StickyRecipient = &recipient
	}
	return in
}

func cloneAdmissionStateDetail(in ConversationDetail) ConversationDetail {
	in.Conversation = cloneAdmissionConversation(in.Conversation)
	in.BuiltinEmployees = slices.Clone(in.BuiltinEmployees)
	if in.Messages != nil {
		msgs := make([]Message, len(in.Messages))
		for i, msg := range in.Messages {
			msg = cloneMessageContent(msg)
			msg.ThreadReferences = slices.Clone(msg.ThreadReferences)
			msg.SkillReferences = cloneSkillReferences(msg.SkillReferences)
			msg.DeliveredAt = cloneLocalTimePtr(msg.DeliveredAt)
			msgs[i] = msg
		}
		in.Messages = msgs
	}
	if in.Turns != nil {
		turns := make([]Turn, len(in.Turns))
		for i, turn := range in.Turns {
			turn.Instructions = cloneInstructions(turn.Instructions)
			turn.MCPSelection = cloneMCPSelection(turn.MCPSelection)
			turn.Thinking = cloneThinking(turn.Thinking)
			turn.DesignSession = cloneDesignSession(turn.DesignSession)
			turn.SkillReferences = cloneSkillReferences(turn.SkillReferences)
			turn.CompletedAt = cloneLocalTimePtr(turn.CompletedAt)
			turn.Model.InputModalities = slices.Clone(turn.Model.InputModalities)
			turns[i] = turn
		}
		in.Turns = turns
	}
	in.Events = slices.Clone(in.Events)
	in.Proposals = slices.Clone(in.Proposals)
	return in
}

func (r *LocalConversationRepository) resolveConversationBinding(ctx context.Context, user, id string) (Conversation, error) {
	if cached, ok := lookupAdmissionBinding(ctx, user, id); ok {
		return cached, nil
	}
	out, err := r.fetchConversationBinding(ctx, user, id)
	if err == nil {
		storeAdmissionBinding(ctx, user, id, out)
	}
	return out, err
}

func (r *LocalConversationRepository) fetchConversationBinding(ctx context.Context, user, id string) (Conversation, error) {
	usePG := r.usePGAuthority()
	if usePG {
		out, err := r.getPGConversationBinding(ctx, user, id)
		if err == nil || !errors.Is(err, ErrNotFound) {
			return out, err
		}
	}
	old, err := r.PostgresRepository.GetConversationBinding(ctx, user, id)
	if err == nil && hostedInControlPlane(old.Type) {
		return old, nil
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		return r.mapHostedBindingError(usePG, err)
	}
	if usePG {
		return Conversation{}, ErrNotFound
	}
	var out Conversation
	err = r.call(ctx, user, api.Request{Operation: "locate", ConversationID: id}, &out)
	return out, err
}

func (r *LocalConversationRepository) mapHostedBindingError(usePG bool, err error) (Conversation, error) {
	if usePG && errors.Is(err, ErrInvalid) {
		return Conversation{}, ErrNotFound
	}
	return Conversation{}, err
}

func (r *LocalConversationRepository) GetConversationState(ctx context.Context, user, ws, id string) (ConversationDetail, error) {
	if cached, ok := lookupAdmissionState(ctx, user, ws, id); ok {
		return cached, nil
	}
	binding, err := r.GetConversationBinding(ctx, user, id)
	if err != nil {
		return ConversationDetail{}, err
	}
	if binding.WorkspaceID != ws {
		return ConversationDetail{}, ErrNotFound
	}
	if hostedInControlPlane(binding.Type) {
		detail, pgErr := r.PostgresRepository.GetConversation(ctx, user, ws, id)
		if pgErr == nil {
			storeAdmissionState(ctx, user, ws, id, detail)
		}
		return detail, pgErr
	}
	var detail ConversationDetail
	if r.usePGAuthority() {
		detail, err = r.getPGConversationState(ctx, user, ws, id)
	} else {
		detail, err = localConversationState(ctx, r.transport, user, ws, id)
	}
	if err != nil {
		return ConversationDetail{}, err
	}
	for _, turn := range detail.Turns {
		r.resumePersonalChat(ctx, Acceptance{Turn: turn})
	}
	marked := []Conversation{detail.Conversation}
	if err = r.markIMOrigins(ctx, user, ws, marked); err != nil {
		return ConversationDetail{}, err
	}
	detail.Conversation = marked[0]
	storeAdmissionState(ctx, user, ws, id, detail)
	return detail, nil
}

func (r *LocalConversationRepository) getPGConversationState(ctx context.Context, user, ws, id string) (ConversationDetail, error) {
	conv, err := r.getPGConversationBinding(ctx, user, id)
	if err != nil {
		return ConversationDetail{}, err
	}
	if conv.WorkspaceID != ws {
		return ConversationDetail{}, ErrNotFound
	}
	return loadPGConversationState(ctx, r.pgAuthority, conv)
}
