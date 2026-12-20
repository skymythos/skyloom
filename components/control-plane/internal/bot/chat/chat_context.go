package workspaceagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

type CleanContextRequest struct {
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
	IdempotencyKey string `json:"-"`
}
type ForkConversationRequest struct {
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
	MessageID      string `json:"messageId"`
	ExcludeTarget  bool   `json:"excludeTarget,omitempty"`
	IdempotencyKey string `json:"-"`
}
type EditQueuedMessageRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	ConversationID   string `json:"conversationId"`
	TurnID           string `json:"turnId"`
	Text             string `json:"text"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}
type contextRepository interface {
	CleanContext(context.Context, string, string, string, string, time.Time) error
	ForkConversation(context.Context, Conversation, []Message) (Conversation, error)
}
type queuedMessageRepository interface {
	EditQueuedMessage(context.Context, string, string, string, string, string, uint64, time.Time) (Turn, error)
}

func (a *Application) CleanContext(ctx context.Context, p identity.Principal, q CleanContextRequest) (ConversationDetail, error) {
	q.IdempotencyKey = strings.TrimSpace(q.IdempotencyKey)
	if q.IdempotencyKey == "" || len(q.IdempotencyKey) > 128 || strings.ContainsAny(q.IdempotencyKey, "\r\n") {
		return ConversationDetail{}, ErrInvalid
	}
	if _, err := a.GetConversation(ctx, p, q.WorkspaceID, q.ConversationID); err != nil {
		return ConversationDetail{}, err
	}
	repository, ok := a.turns.repository.(contextRepository)
	if !ok {
		return ConversationDetail{}, ErrCapabilityUnavailable
	}
	if err := repository.CleanContext(ctx, p.SubjectID, q.WorkspaceID, q.ConversationID, q.IdempotencyKey, a.turns.now().UTC()); err != nil {
		return ConversationDetail{}, err
	}
	return a.GetConversation(ctx, p, q.WorkspaceID, q.ConversationID)
}
func (a *Application) EditQueuedMessage(ctx context.Context, p identity.Principal, q EditQueuedMessageRequest) (Turn, error) {
	if !p.CanAccessWorkspace(q.WorkspaceID) || p.SubjectID == "" {
		return Turn{}, ErrForbidden
	}
	q.Text = strings.TrimSpace(q.Text)
	authoringAllowed := false
	if len(q.Text) > chatMessageMaxBytes {
		detail, err := a.turns.GetConversation(ctx, p.SubjectID, q.WorkspaceID, q.ConversationID)
		if err != nil {
			return Turn{}, err
		}
		authoringAllowed = detail.Conversation.Type == ConversationTypeAssistantChat
	}
	if q.Text == "" || !validChatMessageText(q.Text, authoringAllowed) || q.ExpectedRevision == 0 {
		return Turn{}, ErrInvalid
	}
	repository, ok := a.turns.repository.(queuedMessageRepository)
	if !ok {
		return Turn{}, ErrCapabilityUnavailable
	}
	return repository.EditQueuedMessage(ctx, p.SubjectID, q.WorkspaceID, q.ConversationID, q.TurnID, q.Text, q.ExpectedRevision, a.turns.now().UTC())
}
func (a *Application) ForkConversation(ctx context.Context, p identity.Principal, q ForkConversationRequest) (ConversationDetail, error) {
	if strings.TrimSpace(q.IdempotencyKey) == "" || len(q.IdempotencyKey) > 200 || q.MessageID == "" {
		return ConversationDetail{}, ErrInvalid
	}
	source, err := a.GetConversation(ctx, p, q.WorkspaceID, q.ConversationID)
	if err != nil {
		return ConversationDetail{}, err
	}
	source = withQueuedBoundary(source, q.MessageID)
	repository, ok := a.turns.repository.(contextRepository)
	if !ok {
		return ConversationDetail{}, ErrCapabilityUnavailable
	}
	sum := sha256.Sum256([]byte(p.SubjectID + "\x00" + q.WorkspaceID + "\x00" + q.IdempotencyKey))
	id := "chat-fork-" + hex.EncodeToString(sum[:16])
	if existing, lookupErr := a.turns.GetConversation(ctx, p.SubjectID, q.WorkspaceID, id); lookupErr == nil {
		if existing.Conversation.ParentConversationID != q.ConversationID || existing.Conversation.ParentMessageID != q.MessageID {
			return ConversationDetail{}, ErrIdempotencyConflict
		}
		return existing, nil
	}
	var target *Message
	for i := range source.Messages {
		if source.Messages[i].ID == q.MessageID {
			target = &source.Messages[i]
			break
		}
	}
	if target == nil {
		return ConversationDetail{}, ErrNotFound
	}
	if source.Conversation.ContextStartAt != nil && target.CreatedAt.Before(*source.Conversation.ContextStartAt) {
		source.Conversation.ContextStartAt = nil
	}
	messages, err := ContextMessages(source, q.MessageID, !q.ExcludeTarget)
	if err != nil {
		return ConversationDetail{}, err
	}
	// An explicitly selected user input can be the fork seed even if it has not run.
	if !q.ExcludeTarget {
		found := false
		for _, message := range messages {
			if message.ID == q.MessageID {
				found = true
			}
		}
		if !found {
			messages = append(messages, *target)
		}
	}
	child := source.Conversation
	child.ID = id
	child.ParentConversationID = q.ConversationID
	child.ParentMessageID = q.MessageID
	child.ContextStartAt = nil
	if child.ProjectRole == "main" || child.ProjectID != "" {
		child.ProjectRole = "discussion"
	}
	if q.ExcludeTarget && strings.TrimSpace(source.Conversation.Title) != "" {
		child.Title = source.Conversation.Title
	} else {
		child.Title = title("侧聊 · " + target.Text)
	}
	child.CreatedAt = a.turns.now().UTC()
	child.UpdatedAt = child.CreatedAt
	if child.AgentBotID != "" {
		if a.workspace == nil {
			return ConversationDetail{}, ErrCapabilityUnavailable
		}
		binding, prepareErr := a.prepareForkedWorkspace(ctx, p, q.WorkspaceID, id, q.ConversationID, child.ProjectID)
		if prepareErr != nil {
			return ConversationDetail{}, prepareErr
		}
		child.EnvironmentGeneration = binding.EnvironmentGeneration
	}
	// 复制正式正文快照；Turn、提案、租约与执行副作用不进入分叉会话。
	for i := range messages {
		messages[i].ID = id + "-" + stringID(i)
		messages[i].ConversationID = id
		messages[i].TurnID = ""
		messages[i].Action = ""
		messages[i].CreatedAt = child.CreatedAt.Add(time.Duration(i-len(messages)) * time.Microsecond)
	}
	if _, err = repository.ForkConversation(ctx, child, messages); err != nil {
		return ConversationDetail{}, err
	}
	if child.Type == ConversationTypeAgentSession {
		a.upsertConversationDirectoryBestEffort(ctx, p.SubjectID, q.WorkspaceID, []Conversation{child})
	}
	return a.GetConversation(ctx, p, q.WorkspaceID, id)
}
func stringID(i int) string { b, _ := json.Marshal(i); return string(b) }
func latestContextUsage(detail ConversationDetail) *ContextUsage {
	for i := len(detail.Events) - 1; i >= 0; i-- {
		event := detail.Events[i]
		if detail.Conversation.ContextStartAt != nil && event.OccurredAt.Before(*detail.Conversation.ContextStartAt) {
			continue
		}
		switch event.Type {
		case EventTurnSucceeded:
			var data struct {
				ContextUsage *ContextUsage `json:"contextUsage"`
			}
			if json.Unmarshal(event.Data, &data) == nil && data.ContextUsage != nil {
				return data.ContextUsage
			}
		case EventAgentACP:
			var data struct {
				Kind         string        `json:"kind"`
				ContextUsage *ContextUsage `json:"contextUsage"`
			}
			if json.Unmarshal(event.Data, &data) == nil && data.Kind == "usage" && data.ContextUsage != nil {
				return data.ContextUsage
			}
		}
	}
	return nil
}

const (
	maxImportedSessionMessages   = 200
	maxImportedMessageBytes      = 64 << 10
	maxImportedSessionTotalBytes = 512 << 10
)

type ImportConversationMessage struct {
	Role      string `json:"role"`
	Text      string `json:"text"`
	CreatedAt string `json:"createdAt,omitempty"`
}

type ImportConversationRequest struct {
	WorkspaceID       string                      `json:"workspaceId"`
	Title             string                      `json:"title,omitempty"`
	Source            string                      `json:"source,omitempty"`
	ExternalSessionID string                      `json:"externalSessionId,omitempty"`
	ProjectID         string                      `json:"projectId,omitempty"`
	RuntimeID         string                      `json:"runtimeId,omitempty"`
	Messages          []ImportConversationMessage `json:"messages"`
	IdempotencyKey    string                      `json:"-"`
}

type conversationImportRepository interface {
	ImportConversation(context.Context, Conversation, []Message) (Conversation, error)
}

// ImportConversation 将本地扫描得到的 Codex / Claude Code 历史会话导入为平台持久化 Agent 会话。
func (a *Application) ImportConversation(ctx context.Context, p identity.Principal, q ImportConversationRequest) (ConversationDetail, error) {
	if a == nil || p.SubjectID == "" || !p.CanAccessWorkspace(q.WorkspaceID) {
		return ConversationDetail{}, ErrForbidden
	}
	if err := normalizeAndValidateImportRequest(&q); err != nil {
		return ConversationDetail{}, err
	}
	repo, id, err := a.lookupOrReadyImportRepo(ctx, p, q)
	if err != nil {
		return ConversationDetail{}, err
	}
	if existing, lookupErr := a.turns.GetConversation(ctx, p.SubjectID, q.WorkspaceID, id); lookupErr == nil {
		return existing, nil
	} else if !errors.Is(lookupErr, ErrNotFound) {
		return ConversationDetail{}, lookupErr
	}
	conv, messages, err := a.buildImportedConversation(ctx, p, id, q)
	if err != nil {
		return ConversationDetail{}, err
	}
	if _, err = repo.ImportConversation(ctx, conv, messages); err != nil {
		return ConversationDetail{}, err
	}
	a.upsertConversationDirectoryBestEffort(ctx, p.SubjectID, q.WorkspaceID, []Conversation{conv})
	return a.GetConversation(ctx, p, q.WorkspaceID, id)
}

func (a *Application) lookupOrReadyImportRepo(ctx context.Context, p identity.Principal, q ImportConversationRequest) (conversationImportRepository, string, error) {
	if a.agentSessions == nil || a.workspace == nil || a.turns == nil {
		return nil, "", ErrCapabilityUnavailable
	}
	repo, ok := a.turns.repository.(conversationImportRepository)
	if !ok {
		return nil, "", ErrCapabilityUnavailable
	}
	sum := sha256.Sum256([]byte(p.SubjectID + "\x00" + q.WorkspaceID + "\x00import\x00" + q.IdempotencyKey))
	return repo, "chat-import-" + hex.EncodeToString(sum[:16]), nil
}

func (a *Application) buildImportedConversation(ctx context.Context, p identity.Principal, id string, q ImportConversationRequest) (Conversation, []Message, error) {
	selection, err := a.agentSessions.ResolveAgentSession(ctx, p, q.WorkspaceID, "assistant")
	if err != nil {
		return Conversation{}, nil, err
	}
	if selection.AgentBotID == "" || selection.Revision == 0 {
		return Conversation{}, nil, ErrInvalid
	}
	actionMode, err := a.resolvePreparedActionMode(ctx, p, PrepareConversationRequest{WorkspaceID: q.WorkspaceID})
	if err != nil {
		return Conversation{}, nil, err
	}
	binding, err := a.prepareProjectWorkspace(ctx, p, q.WorkspaceID, id, q.ProjectID)
	if err != nil {
		return Conversation{}, nil, err
	}
	if binding.EnvironmentGeneration == 0 {
		return Conversation{}, nil, ErrInvalid
	}
	now := a.turns.now().UTC()
	messages, earliest, latest := buildImportedMessages(id, q.Messages, now)
	createdAt, updatedAt := clampImportedTimestamps(earliest, latest, now)
	conv := Conversation{
		ID: id, UserID: p.SubjectID, WorkspaceID: q.WorkspaceID, Type: ConversationTypeAgentSession,
		ProjectID: q.ProjectID, Title: resolvedImportedTitle(q), ActionMode: actionMode, ActionModeRevision: 1,
		AgentBotID: selection.AgentBotID, AgentBotRevision: selection.Revision,
		EnvironmentGeneration: binding.EnvironmentGeneration, RuntimeID: q.RuntimeID,
		CreatedAt: createdAt, UpdatedAt: updatedAt,
	}
	if conv.ProjectID != "" {
		conv.ProjectRole = "discussion"
	}
	return conv, messages, nil
}

func clampImportedTimestamps(earliest, latest, now time.Time) (time.Time, time.Time) {
	if latest.After(now) {
		latest = now
	}
	if earliest.After(latest) {
		earliest = latest
	}
	return earliest, latest
}

func normalizeAndValidateImportRequest(q *ImportConversationRequest) error {
	q.WorkspaceID = strings.TrimSpace(q.WorkspaceID)
	q.Title = strings.TrimSpace(q.Title)
	q.Source = strings.TrimSpace(q.Source)
	q.ExternalSessionID = strings.TrimSpace(q.ExternalSessionID)
	q.ProjectID = strings.TrimSpace(q.ProjectID)
	q.RuntimeID = strings.TrimSpace(q.RuntimeID)
	q.IdempotencyKey = strings.TrimSpace(q.IdempotencyKey)
	if !validImportMetadata(q) {
		return ErrInvalid
	}
	return validateImportedMessages(q.Messages)
}

func validImportMetadata(q *ImportConversationRequest) bool {
	if q.WorkspaceID == "" || q.IdempotencyKey == "" || len(q.IdempotencyKey) > 200 || strings.ContainsAny(q.IdempotencyKey, "\r\n") {
		return false
	}
	if !agentruntime.ValidImportSource(q.Source) {
		return false
	}
	return resolveImportRuntime(q)
}

func resolveImportRuntime(q *ImportConversationRequest) bool {
	if q.RuntimeID != "" {
		return validAgentRuntime(q.RuntimeID)
	}
	if q.Source != "" && validAgentRuntime(q.Source) {
		q.RuntimeID = q.Source
	} else {
		q.RuntimeID = DefaultMainAgentRuntime
	}
	return true
}

func validateImportedMessages(msgs []ImportConversationMessage) error {
	if len(msgs) == 0 || len(msgs) > maxImportedSessionMessages {
		return ErrInvalid
	}
	totalBytes := 0
	for i := range msgs {
		role := strings.TrimSpace(msgs[i].Role)
		text := strings.TrimSpace(msgs[i].Text)
		if (role != "user" && role != "assistant") || text == "" || len(text) > maxImportedMessageBytes {
			return ErrInvalid
		}
		totalBytes += len(text)
		if totalBytes > maxImportedSessionTotalBytes {
			return ErrInvalid
		}
		msgs[i].Role = role
		msgs[i].Text = text
		msgs[i].CreatedAt = strings.TrimSpace(msgs[i].CreatedAt)
	}
	return nil
}

func resolvedImportedTitle(q ImportConversationRequest) string {
	if q.Title != "" {
		return title(q.Title)
	}
	for _, m := range q.Messages {
		if m.Role == "user" && m.Text != "" {
			return title(strings.Join(strings.Fields(m.Text), " "))
		}
	}
	return "导入会话"
}

func buildImportedMessages(conversationID string, raw []ImportConversationMessage, now time.Time) ([]Message, time.Time, time.Time) {
	messages := make([]Message, len(raw))
	baseFallback := now.Add(-time.Duration(len(raw)) * time.Millisecond)
	var prev time.Time
	for i, m := range raw {
		ts := parseImportMessageTime(m.CreatedAt)
		if ts.IsZero() {
			ts = baseFallback.Add(time.Duration(i) * time.Millisecond)
		}
		if !prev.IsZero() && !ts.After(prev) {
			ts = prev.Add(time.Microsecond)
		}
		prev = ts
		messages[i] = Message{
			ID:             conversationID + "-" + strconv.Itoa(i),
			ConversationID: conversationID,
			Role:           m.Role,
			Text:           m.Text,
			CreatedAt:      ts,
		}
	}
	return messages, messages[0].CreatedAt, messages[len(messages)-1].CreatedAt
}

func parseImportMessageTime(raw string) time.Time {
	if raw == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}
