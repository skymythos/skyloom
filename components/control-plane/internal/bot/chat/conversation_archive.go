package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5"
)

const archivedConversationPreviewMaxRunes = 120

type ArchiveConversationRequest struct {
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
	Archived       bool   `json:"archived"`
}

type conversationArchiver interface {
	ArchiveConversation(ctx context.Context, userID, workspaceID, conversationID string, archived bool, now time.Time) (Conversation, error)
}

func isQuickChatRecord(c Conversation) bool {
	return c.Type == ConversationTypeAgentSession && c.ProjectID == "" && c.ThreadID == ""
}

func isArchivedQuickChatRecord(c Conversation) bool {
	return c.Archived && isQuickChatRecord(c)
}

func excludeArchivedConversations(items []Conversation) []Conversation {
	filtered := make([]Conversation, 0, len(items))
	for _, item := range items {
		if !item.Archived {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func filterConversationArchive(items []Conversation, archived *bool) []Conversation {
	if archived == nil {
		return items
	}
	filtered := make([]Conversation, 0, len(items))
	for _, item := range items {
		if item.Archived == *archived {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func (r *LocalConversationRepository) ArchiveConversation(ctx context.Context, userID, workspaceID, conversationID string, archived bool, _ time.Time) (Conversation, error) {
	if r.PostgresRepository != nil {
		c, err := r.GetConversationBinding(ctx, userID, conversationID)
		if err != nil {
			return Conversation{}, err
		}
		if c.WorkspaceID != workspaceID {
			return Conversation{}, ErrNotFound
		}
		if hostedInControlPlane(c.Type) {
			return Conversation{}, ErrConflict
		}
	}
	raw, err := json.Marshal(struct {
		Archived bool `json:"archived"`
	}{Archived: archived})
	if err != nil {
		return Conversation{}, err
	}
	var out Conversation
	if err = r.call(ctx, userID, api.Request{
		Operation:      "archive",
		WorkspaceID:    workspaceID,
		ConversationID: conversationID,
		Value:          raw,
	}, &out); err != nil {
		return Conversation{}, err
	}
	marked := []Conversation{out}
	if err = r.markIMOrigins(ctx, userID, workspaceID, marked); err != nil {
		return Conversation{}, err
	}
	return marked[0], nil
}

func (r *PostgresRepository) ArchiveConversation(ctx context.Context, userID, workspaceID, conversationID string, _ bool, _ time.Time) (Conversation, error) {
	if r == nil || r.pool == nil {
		return Conversation{}, ErrInvalid
	}
	var kind ConversationType
	err := r.pool.QueryRow(ctx, `SELECT conversation_type FROM workspace_chat_conversations WHERE id=$1 AND user_id=$2 AND workspace_id=$3 AND deleted_at IS NULL`, conversationID, userID, workspaceID).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return Conversation{}, ErrNotFound
	}
	if err != nil {
		return Conversation{}, err
	}
	return Conversation{}, ErrConflict
}

func (s *Service) ArchiveConversation(ctx context.Context, userID, workspaceID, conversationID string, archived bool) (Conversation, error) {
	userID, workspaceID, conversationID = strings.TrimSpace(userID), strings.TrimSpace(workspaceID), strings.TrimSpace(conversationID)
	if userID == "" || workspaceID == "" || conversationID == "" {
		return Conversation{}, ErrInvalid
	}
	archiver, ok := s.repository.(conversationArchiver)
	if !ok {
		return Conversation{}, ErrCapabilityUnavailable
	}
	return archiver.ArchiveConversation(ctx, userID, workspaceID, conversationID, archived, s.now().UTC())
}

func (a *Application) ArchiveConversation(ctx context.Context, principal identity.Principal, request ArchiveConversationRequest) (Conversation, error) {
	request.WorkspaceID = strings.TrimSpace(request.WorkspaceID)
	request.ConversationID = strings.TrimSpace(request.ConversationID)
	if a == nil || principal.SubjectID == "" || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return Conversation{}, ErrForbidden
	}
	if a.turns == nil {
		return Conversation{}, ErrCapabilityUnavailable
	}
	conv, err := a.turns.ArchiveConversation(ctx, principal.SubjectID, request.WorkspaceID, request.ConversationID, request.Archived)
	if err != nil {
		return Conversation{}, err
	}
	if conv.Type == ConversationTypeAgentSession {
		a.upsertConversationDirectoryBestEffort(ctx, principal.SubjectID, request.WorkspaceID, []Conversation{conv})
	}
	return conv, nil
}

func (s *Service) ListArchivedConversationsPage(ctx context.Context, owner, workspace string, page, size int) (ConversationPage, error) {
	owner, workspace = strings.TrimSpace(owner), strings.TrimSpace(workspace)
	query, err := conversationListQuery(page, size)
	if err != nil || !validConversationListScope(owner, workspace, ConversationTypeAgentSession, query) {
		return ConversationPage{}, ErrInvalid
	}
	archivedOnly := true
	query.Archived = &archivedOnly
	if repository, ok := s.repository.(personalConversationPager); ok {
		result, pageErr := repository.ListPersonalConversationPage(ctx, owner, workspace, ConversationTypeAgentSession, query)
		if pageErr != nil {
			return ConversationPage{}, pageErr
		}
		return result, nil
	}
	items, err := s.ListConversations(ctx, owner, workspace, ConversationTypeAgentSession)
	if err != nil {
		return ConversationPage{}, err
	}
	filtered := make([]Conversation, 0, len(items))
	for _, item := range items {
		if isArchivedQuickChatRecord(item) {
			filtered = append(filtered, item)
		}
	}
	sortConversationDirectory(filtered)
	return sliceConversationPage(filtered, query), nil
}

func (a *Application) ListArchivedConversationsPage(ctx context.Context, principal identity.Principal, workspaceID string, page, size int) (ConversationPage, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if a == nil || principal.SubjectID == "" || !principal.CanAccessWorkspace(workspaceID) {
		return ConversationPage{}, ErrForbidden
	}
	if a.turns == nil {
		return ConversationPage{}, ErrCapabilityUnavailable
	}
	result, err := a.turns.ListArchivedConversationsPage(ctx, principal.SubjectID, workspaceID, page, size)
	if err == nil {
		a.upsertConversationDirectoryBestEffort(ctx, principal.SubjectID, workspaceID, result.Items)
		return result, nil
	}
	if !errors.Is(err, ErrAgentServerUnavailable) {
		return ConversationPage{}, err
	}
	return a.coldArchivedConversationsPage(ctx, principal, workspaceID, page, size, err)
}

func (a *Application) coldArchivedConversationsPage(ctx context.Context, principal identity.Principal, workspaceID string, page, size int, liveErr error) (ConversationPage, error) {
	cold, snapshot := a.coldSandboxDirectoryAvailable(ctx, principal)
	if !cold {
		return ConversationPage{}, liveErr
	}
	query, qErr := conversationListQuery(page, size)
	if qErr != nil {
		return ConversationPage{}, qErr
	}
	if !snapshot.Exists {
		return ConversationPage{Items: []Conversation{}, Total: 0}, nil
	}
	cached, _, cacheErr := a.wakeStore.LoadCachedConversations(ctx, principal.SubjectID, workspaceID)
	if cacheErr != nil {
		return ConversationPage{}, cacheErr
	}
	filtered := make([]Conversation, 0, len(cached))
	for _, item := range cached {
		if isArchivedQuickChatRecord(item) {
			filtered = append(filtered, item)
		}
	}
	sortConversationDirectory(filtered)
	_ = sort.SliceStable
	return sliceConversationPage(filtered, query), nil
}
