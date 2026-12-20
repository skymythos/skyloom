package chattest

import (
	"context"
	"sort"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

func (r *MemoryRepository) ListConversations(_ context.Context, userID, workspaceID string, conversationType workspaceagent.ConversationType) ([]workspaceagent.Conversation, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	values := make([]workspaceagent.Conversation, 0)
	for _, conversation := range r.Conversations {
		if conversation.UserID == userID && conversation.WorkspaceID == workspaceID && (conversationType == "" || conversation.Type == conversationType) {
			values = append(values, conversation)
		}
	}
	sort.Slice(values, func(i, j int) bool { return values[i].UpdatedAt.After(values[j].UpdatedAt) })
	return values, nil
}

func (r *MemoryRepository) GetConversationBinding(_ context.Context, userID, conversationID string) (workspaceagent.Conversation, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	conversation, exists := r.Conversations[conversationID]
	if !exists || conversation.UserID != userID {
		return workspaceagent.Conversation{}, workspaceagent.ErrNotFound
	}
	return conversation, nil
}

func (r *MemoryRepository) conversationMessagesLocked(conversationID string) []workspaceagent.Message {
	allMessages := make([]workspaceagent.Message, 0)
	for _, message := range r.Messages {
		if message.ConversationID != conversationID {
			continue
		}
		message = workspaceagent.CloneMessageContent(message)
		message.SkillReferences = workspaceagent.CloneSkillReferences(message.SkillReferences)
		allMessages = append(allMessages, message)
	}
	return allMessages
}

func (r *MemoryRepository) conversationTurnsAndEventsLocked(conversationID string) ([]workspaceagent.Turn, []workspaceagent.Event) {
	turns := []workspaceagent.Turn{}
	events := []workspaceagent.Event{}
	for _, turn := range r.Turns {
		if turn.ConversationID != conversationID {
			continue
		}
		message := r.Messages[turn.MessageID]
		turn.Text = message.Text
		turn.SkillReferences = workspaceagent.CloneSkillReferences(message.SkillReferences)
		turns = append(turns, CloneTurn(turn))
		for _, event := range r.Events[turn.ID] {
			events = append(events, cloneEvent(event))
		}
	}
	return turns, events
}

func (r *MemoryRepository) GetConversation(_ context.Context, userID, workspaceID, conversationID string) (workspaceagent.ConversationDetail, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	conversation, exists := r.Conversations[conversationID]
	if !exists || conversation.UserID != userID || conversation.WorkspaceID != workspaceID {
		return workspaceagent.ConversationDetail{}, workspaceagent.ErrNotFound
	}
	state := r.QueueStates[conversationID]
	if state.Revision == 0 {
		state.Revision = 1
	}
	allMessages := r.conversationMessagesLocked(conversationID)
	turns, events := r.conversationTurnsAndEventsLocked(conversationID)
	turnSequences := make(map[string]uint64, len(turns))
	for runID, job := range r.Jobs {
		turnSequences[job.TurnID] = r.queueSequences[runID]
	}
	sort.Slice(turns, func(i, j int) bool { return turnSequences[turns[i].ID] < turnSequences[turns[j].ID] })
	sort.Slice(events, func(i, j int) bool { return events[i].Cursor < events[j].Cursor })
	return workspaceagent.ConversationDetail{Queue: state, Conversation: conversation, Messages: workspaceagent.ProjectConversationMessages(allMessages, turns), Turns: turns, Events: events}, nil
}

func (r *MemoryRepository) RenameConversation(_ context.Context, userID, workspaceID, conversationID, title string, now time.Time) (workspaceagent.Conversation, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	value, ok := r.Conversations[conversationID]
	if !ok || value.UserID != userID || value.WorkspaceID != workspaceID {
		return workspaceagent.Conversation{}, workspaceagent.ErrNotFound
	}
	value.Title, value.UpdatedAt = title, now
	r.Conversations[conversationID] = value
	return value, nil
}

func (r *MemoryRepository) DeleteConversation(_ context.Context, userID, workspaceID, conversationID string, _ time.Time) error {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	value, ok := r.Conversations[conversationID]
	if !ok || value.UserID != userID || value.WorkspaceID != workspaceID {
		return workspaceagent.ErrNotFound
	}
	for _, turn := range r.Turns {
		if turn.ConversationID == conversationID && (turn.Status == workspaceagent.TurnQueued || turn.Status == workspaceagent.TurnRunning) {
			return workspaceagent.ErrTurnActive
		}
	}
	delete(r.Conversations, conversationID)
	return nil
}

func (r *MemoryRepository) SubscribeEvents(ctx context.Context, userID, workspaceID, conversationID string, afterCursor uint64) (workspaceagent.EventSubscription, error) {
	if ctx == nil || userID == "" || workspaceID == "" || conversationID == "" {
		return workspaceagent.EventSubscription{}, workspaceagent.ErrInvalid
	}
	r.Mu.Lock()
	conversation, exists := r.Conversations[conversationID]
	if !exists || conversation.UserID != userID || conversation.WorkspaceID != workspaceID {
		r.Mu.Unlock()
		return workspaceagent.EventSubscription{}, workspaceagent.ErrNotFound
	}
	id, err := workspaceagent.Token()
	if err != nil {
		r.Mu.Unlock()
		return workspaceagent.EventSubscription{}, err
	}
	subscriber := &memoryEventSubscriber{userID: userID, workspaceID: workspaceID, conversationID: conversationID, signal: make(chan struct{}, 1)}
	r.subscribers[id] = subscriber
	backlog := r.eventsAfterCursorLocked(conversationID, afterCursor)
	replayCursor := afterCursor
	if len(backlog) > 0 {
		replayCursor = backlog[len(backlog)-1].Cursor
	}
	r.Mu.Unlock()

	Events := make(chan workspaceagent.Event)
	go r.streamMemoryEvents(ctx, id, subscriber, replayCursor, Events)
	return workspaceagent.EventSubscription{ID: "workspace-agent-" + id, Backlog: backlog, Events: Events}, nil
}
