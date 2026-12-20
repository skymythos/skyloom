package chattest

import (
	"context"
	"strings"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (r *MemoryRepository) ClaimMemoryEvidence(ctx context.Context, owner string, limit uint, lease time.Duration, now time.Time) ([]workspaceagent.MemoryEvidenceDelivery, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.Mu.Lock()
	defer r.Mu.Unlock()
	values := make([]workspaceagent.MemoryEvidenceDelivery, 0, limit)
	for id, entry := range r.MemoryEvidence {
		if uint(len(values)) >= limit {
			break
		}
		if entry.state == "succeeded" || entry.state == "dead" || entry.availableAt.After(now) || entry.state == "leased" && entry.leaseUntil.After(now) {
			continue
		}
		entry.state, entry.leaseOwner, entry.leaseUntil = "leased", owner, now.Add(lease)
		r.MemoryEvidence[id] = entry
		values = append(values, entry.value)
	}
	return values, nil
}

func (r *MemoryRepository) CompleteMemoryEvidence(ctx context.Context, id, owner string, _ time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.Mu.Lock()
	defer r.Mu.Unlock()
	entry, ok := r.MemoryEvidence[id]
	if !ok || entry.state != "leased" || entry.leaseOwner != owner {
		return workspaceagent.ErrConflict
	}
	entry.state, entry.leaseOwner, entry.leaseUntil = "succeeded", "", time.Time{}
	r.MemoryEvidence[id] = entry
	return nil
}

func (r *MemoryRepository) RetryMemoryEvidence(ctx context.Context, id, owner, _ string, availableAt time.Time, dead bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.Mu.Lock()
	defer r.Mu.Unlock()
	entry, ok := r.MemoryEvidence[id]
	if !ok || entry.state != "leased" || entry.leaseOwner != owner {
		return workspaceagent.ErrConflict
	}
	entry.value.Attempts++
	entry.state, entry.availableAt, entry.leaseOwner, entry.leaseUntil = "pending", availableAt, "", time.Time{}
	if dead {
		entry.state = "dead"
	}
	r.MemoryEvidence[id] = entry
	return nil
}

func (r *MemoryRepository) CleanContext(_ context.Context, userID, workspaceID, conversationID, idempotencyKey string, now time.Time) error {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	c, ok := r.Conversations[conversationID]
	if !ok || c.UserID != userID || c.WorkspaceID != workspaceID {
		return workspaceagent.ErrNotFound
	}
	key := workspaceagent.ContextResetKey(userID, workspaceID, idempotencyKey)
	if reset, exists := r.contextResets[key]; exists {
		if reset.ConversationID != conversationID {
			return workspaceagent.ErrIdempotencyConflict
		}
		return nil
	}
	for _, turn := range r.Turns {
		if turn.ConversationID == conversationID && (turn.Status == workspaceagent.TurnQueued || turn.Status == workspaceagent.TurnRunning) {
			return workspaceagent.ErrTurnActive
		}
	}
	c.ContextStartAt = &now
	c.UpdatedAt = now
	r.Conversations[conversationID] = c
	r.contextResets[key] = contextReset{ConversationID: conversationID, ResetAt: now}
	return nil
}

func (r *MemoryRepository) ForkConversation(_ context.Context, child workspaceagent.Conversation, Messages []workspaceagent.Message) (workspaceagent.Conversation, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	parent, ok := r.Conversations[child.ParentConversationID]
	if !ok || parent.UserID != child.UserID || parent.WorkspaceID != child.WorkspaceID {
		return workspaceagent.Conversation{}, workspaceagent.ErrNotFound
	}
	if existing, ok := r.Conversations[child.ID]; ok {
		if existing.ParentConversationID != child.ParentConversationID || existing.ParentMessageID != child.ParentMessageID {
			return workspaceagent.Conversation{}, workspaceagent.ErrIdempotencyConflict
		}
		return existing, nil
	}
	r.Conversations[child.ID] = child
	for _, message := range Messages {
		message = workspaceagent.CloneMessageContent(message)
		message.SkillReferences = workspaceagent.CloneSkillReferences(message.SkillReferences)
		if message.DeliveredAt == nil {
			deliveredAt := message.CreatedAt
			message.DeliveredAt = &deliveredAt
		}
		r.Messages[message.ID] = message
	}
	return child, nil
}

func (r *MemoryRepository) ImportConversation(_ context.Context, c workspaceagent.Conversation, Messages []workspaceagent.Message) (workspaceagent.Conversation, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if existing, ok := r.Conversations[c.ID]; ok {
		if existing.UserID != c.UserID || existing.WorkspaceID != c.WorkspaceID {
			return workspaceagent.Conversation{}, workspaceagent.ErrConflict
		}
		return existing, nil
	}
	r.Conversations[c.ID] = c
	for _, message := range Messages {
		message = workspaceagent.CloneMessageContent(message)
		message.SkillReferences = workspaceagent.CloneSkillReferences(message.SkillReferences)
		if message.DeliveredAt == nil {
			deliveredAt := message.CreatedAt
			message.DeliveredAt = &deliveredAt
		}
		r.Messages[message.ID] = message
	}
	return c, nil
}

func (r *MemoryRepository) ArchiveConversation(_ context.Context, userID, workspaceID, conversationID string, archived bool, now time.Time) (workspaceagent.Conversation, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	value, ok := r.Conversations[conversationID]
	if !ok || value.UserID != userID || value.WorkspaceID != workspaceID {
		return workspaceagent.Conversation{}, workspaceagent.ErrNotFound
	}
	if !workspaceagent.IsQuickChatRecord(value) {
		return workspaceagent.Conversation{}, workspaceagent.ErrConflict
	}
	if value.Archived != archived {
		value.Archived = archived
		value.UpdatedAt = now
		stored := value
		stored.LastMessagePreview = ""
		r.Conversations[conversationID] = stored
	}
	value.LastMessagePreview = r.latestMessagePreviewLocked(conversationID)
	return value, nil
}

func (r *MemoryRepository) latestMessagePreviewLocked(conversationID string) string {
	var best workspaceagent.Message
	found := false
	for _, msg := range r.Messages {
		if msg.ConversationID != conversationID {
			continue
		}
		trimmed := strings.Join(strings.Fields(strings.TrimSpace(msg.Text)), " ")
		if trimmed == "" {
			continue
		}
		if !found || msg.CreatedAt.After(best.CreatedAt) || (msg.CreatedAt.Equal(best.CreatedAt) && msg.ID > best.ID) {
			best = msg
			found = true
		}
	}
	if !found {
		return ""
	}
	normalized := strings.Join(strings.Fields(strings.TrimSpace(best.Text)), " ")
	runes := []rune(normalized)
	if len(runes) <= workspaceagent.ArchivedConversationPreviewMaxRunes {
		return normalized
	}
	return string(runes[:workspaceagent.ArchivedConversationPreviewMaxRunes-1]) + "…"
}

func (r *MemoryRepository) ControlQueue(_ context.Context, user, ws, conversation string, command api.QueueControl, now time.Time) (api.QueueState, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	c, ok := r.Conversations[conversation]
	if !ok || c.UserID != user || c.WorkspaceID != ws {
		return api.QueueState{}, workspaceagent.ErrNotFound
	}
	next, err := workspaceagent.QueueStateTransition(r.QueueStates[conversation], command)
	if err != nil {
		return next, err
	}
	if err = r.applyMemoryQueueTarget(conversation, command, next.Revision, now); err != nil {
		return next, err
	}
	r.QueueStates[conversation] = next
	return next, nil
}

func (r *MemoryRepository) applyMemoryQueueTarget(conversation string, command api.QueueControl, priority uint64, now time.Time) error {
	if command.Action != "insert" && command.Action != "begin_edit" {
		return nil
	}
	turn, ok := r.Turns[command.TurnID]
	if !ok || turn.ConversationID != conversation {
		return workspaceagent.ErrNotFound
	}
	if turn.Revision != command.ExpectedRevision || turn.Status != workspaceagent.TurnQueued || !r.queuedMemoryJob(turn.ID) {
		return workspaceagent.ErrConflict
	}
	if command.Action == "insert" {
		turn.QueuePriority = priority
		turn.UpdatedAt = now
		r.Turns[turn.ID] = turn
	}
	return nil
}

func (r *MemoryRepository) queuedMemoryJob(id string) bool {
	for _, job := range r.Jobs {
		if job.TurnID == id {
			return job.State == workspaceagent.JobQueued && job.Attempts == 0
		}
	}
	return false
}

func canEditQueuedTurn(turn workspaceagent.Turn, job workspaceagent.Job, expectedRevision uint64) bool {
	return turn.Status == workspaceagent.TurnQueued && job.State == workspaceagent.JobQueued && job.Attempts == 0 && turn.Revision == expectedRevision
}

func (r *MemoryRepository) EditQueuedMessage(_ context.Context, userID, workspaceID, conversationID, turnID, text string, expectedRevision uint64, now time.Time) (workspaceagent.Turn, error) {
	if strings.TrimSpace(text) == "" || expectedRevision == 0 {
		return workspaceagent.Turn{}, workspaceagent.ErrInvalid
	}
	r.Mu.Lock()
	defer r.Mu.Unlock()
	turn, ok := r.Turns[turnID]
	if !ok || turn.UserID != userID || turn.WorkspaceID != workspaceID || turn.ConversationID != conversationID {
		return workspaceagent.Turn{}, workspaceagent.ErrNotFound
	}
	runID, job, found := r.findJobByTurnLocked(turnID)
	if !found || runID == "" {
		return workspaceagent.Turn{}, workspaceagent.ErrNotFound
	}
	if !canEditQueuedTurn(turn, job, expectedRevision) {
		return workspaceagent.Turn{}, workspaceagent.ErrConflict
	}
	message := r.Messages[turn.MessageID]
	message.Text = text
	turn.Revision++
	turn.UpdatedAt = now
	r.Messages[message.ID], r.Turns[turn.ID] = message, turn
	return CloneTurn(turn), nil
}

func (r *MemoryRepository) ListRecallTurns(_ context.Context, user string, q api.RecallTurnQuery) (api.RecallTurnPage, error) {
	if q.Limit == 0 {
		q.Limit = 10
	}
	if err := workspaceagent.ValidRecallQuery(user, q); err != nil {
		return api.RecallTurnPage{}, err
	}
	cursor, _ := api.ParseRecallTurnCursor(q.Cursor)
	r.Mu.Lock()
	defer r.Mu.Unlock()
	items := []api.RecallTurn{}
	for _, t := range r.Turns {
		c, ok := r.Conversations[t.ConversationID]
		if !ok || t.UserID != user || c.UserID != user || c.WorkspaceID != q.WorkspaceID {
			continue
		}
		v := workspaceagent.ProjectRecallTurn(c, t)
		if !cursor.CreatedAt.IsZero() && !workspaceagent.RecallBefore(v, api.RecallTurn{CreatedAt: cursor.CreatedAt, TurnID: cursor.TurnID}) {
			continue
		}
		items = append(items, v)
	}
	return workspaceagent.RecallPage(items, q), nil
}

func (r *MemoryRepository) GetRuntimeSettings(_ context.Context) (workspaceagent.RuntimeSettings, error) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if r.runtimeSettings == nil {
		return workspaceagent.RuntimeSettings{}, workspaceagent.ErrNotFound
	}
	copied := *r.runtimeSettings
	if copied.SmartApprovalModel != nil {
		ref := *copied.SmartApprovalModel
		copied.SmartApprovalModel = &ref
	}
	if copied.UpdatedAt != nil {
		ts := *copied.UpdatedAt
		copied.UpdatedAt = &ts
	}
	return copied, nil
}

func (r *MemoryRepository) SaveRuntimeSettings(_ context.Context, value workspaceagent.RuntimeSettings, expected uint64) (workspaceagent.RuntimeSettings, error) {
	if !workspaceagent.ValidAssistantTurnTimeoutMinutes(value.TurnTimeoutMinutes) || strings.TrimSpace(value.UpdatedBy) == "" {
		return workspaceagent.RuntimeSettings{}, workspaceagent.ErrInvalid
	}
	r.Mu.Lock()
	defer r.Mu.Unlock()
	var currentRevision uint64
	if r.runtimeSettings != nil {
		currentRevision = r.runtimeSettings.Revision
	}
	if currentRevision != expected {
		return workspaceagent.RuntimeSettings{}, workspaceagent.ErrConflict
	}
	value.Revision = currentRevision + 1
	stored := workspaceagent.NormalizeRuntimeSettings(value)
	now := time.Now().UTC()
	if stored.UpdatedAt != nil {
		now = stored.UpdatedAt.UTC()
	}
	stored.UpdatedAt = &now
	copied := stored
	if copied.SmartApprovalModel != nil {
		ref := *copied.SmartApprovalModel
		copied.SmartApprovalModel = &ref
	}
	r.runtimeSettings = &copied
	return stored, nil
}

func (r *MemoryRepository) AppendToolActivity(_ context.Context, lease workspaceagent.Lease, event workspaceagent.Event) error {
	if !workspaceagent.ValidToolActivity(event) {
		return workspaceagent.ErrInvalid
	}
	r.Mu.Lock()
	defer r.Mu.Unlock()
	job, ok := r.Jobs[lease.Job.RunID]
	now := time.Now().UTC()
	if !ok || job.TurnID != lease.Turn.ID || job.State != workspaceagent.JobLeased || job.LeaseToken != lease.Job.LeaseToken || job.LeaseUntil == nil || !job.LeaseUntil.After(now) {
		return workspaceagent.ErrLeaseLost
	}
	turn := r.Turns[job.TurnID]
	if turn.Status != workspaceagent.TurnRunning {
		return workspaceagent.ErrLeaseLost
	}
	turn.NextEventSequence++
	event = cloneEvent(event)
	event.TurnID, event.Sequence, event.OccurredAt = turn.ID, turn.NextEventSequence, now
	r.Turns[turn.ID] = turn
	event = r.AssignCursorLocked(event)
	r.Events[turn.ID] = append(r.Events[turn.ID], event)
	r.PublishLocked(event)
	return nil
}

func (r *MemoryRepository) canSwitchPreparedRuntimeLocked(conversation workspaceagent.Conversation) bool {
	if conversation.Type != workspaceagent.ConversationTypeAgentSession || conversation.ThreadID != "" || conversation.ParentConversationID != "" || (conversation.ProjectID != "" && conversation.ProjectRole != "discussion") {
		return false
	}
	for _, turn := range r.Turns {
		if turn.ConversationID == conversation.ID {
			return false
		}
	}
	return true
}

func clearLease(job *workspaceagent.Job) {
	job.LeaseOwner, job.LeaseToken, job.LeaseUntil = "", "", nil
}

func AcceptanceKey(workspaceID, userID, key string) string {
	return workspaceID + "\x00" + userID + "\x00" + key
}

func cloneEvent(value workspaceagent.Event) workspaceagent.Event {
	value.Data = append([]byte(nil), value.Data...)
	return value
}

func cloneJob(value workspaceagent.Job) workspaceagent.Job {
	value.Checkpoint = append([]byte(nil), value.Checkpoint...)
	if value.LeaseUntil != nil {
		c := *value.LeaseUntil
		value.LeaseUntil = &c
	}
	if value.CompletedAt != nil {
		c := *value.CompletedAt
		value.CompletedAt = &c
	}
	return value
}

func CloneAcceptance(value workspaceagent.Acceptance) workspaceagent.Acceptance {
	value.Conversation.AssistantFeatures = append([]workspaceagent.AssistantFeature(nil), value.Conversation.AssistantFeatures...)
	value.Message.SkillReferences = workspaceagent.CloneSkillReferences(value.Message.SkillReferences)
	if value.Message.DeliveredAt != nil {
		c := *value.Message.DeliveredAt
		value.Message.DeliveredAt = &c
	}
	value.Turn = CloneTurn(value.Turn)
	value.Job = cloneJob(value.Job)
	value.Events = append([]workspaceagent.Event(nil), value.Events...)
	for index := range value.Events {
		value.Events[index] = cloneEvent(value.Events[index])
	}
	return value
}

func CloneTurn(value workspaceagent.Turn) workspaceagent.Turn {
	if value.Model.Pricing.Prices.LongContext != nil {
		tier := *value.Model.Pricing.Prices.LongContext
		value.Model.Pricing.Prices.LongContext = &tier
	}
	value.Thinking = workspaceagent.CloneThinking(value.Thinking)
	value.MCPSelection = workspaceagent.CloneMCPSelection(value.MCPSelection)
	value.Instructions = workspaceagent.CloneInstructions(value.Instructions)
	value.DesignSession = workspaceagent.CloneDesignSession(value.DesignSession)
	value.SkillReferences = workspaceagent.CloneSkillReferences(value.SkillReferences)
	return value
}
