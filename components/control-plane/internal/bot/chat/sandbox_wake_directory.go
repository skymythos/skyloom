package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5"
)

const maxCachedDirectoryConversations = 1000

type slimCachedThread struct {
	ID                   string                 `json:"id"`
	WorkspaceID          string                 `json:"workspaceId"`
	ProjectID            string                 `json:"projectId"`
	ParentConversationID string                 `json:"parentConversationId"`
	Kind                 string                 `json:"kind,omitempty"`
	Source               string                 `json:"source,omitempty"`
	SourceMessageID      string                 `json:"sourceMessageId,omitempty"`
	SourceTurnID         string                 `json:"sourceTurnId,omitempty"`
	WorkItemID           string                 `json:"workItemId,omitempty"`
	Name                 string                 `json:"name"`
	Title                string                 `json:"title"`
	State                api.ThreadState        `json:"state"`
	ReviewStatus         api.ThreadReviewStatus `json:"reviewStatus,omitempty"`
	Archived             bool                   `json:"archived,omitempty"`
	ActiveTurnCount      int                    `json:"activeTurnCount"`
	LastTurnStatus       string                 `json:"lastTurnStatus,omitempty"`
	RuntimeID            string                 `json:"runtimeId,omitempty"`
	ModelRef             *api.ThreadModelRef    `json:"modelRef,omitempty"`
	Repositories         []api.ThreadRepository `json:"repositories"`
	RootPath             string                 `json:"rootPath,omitempty"`
	Revision             uint64                 `json:"revision"`
	CreatedAt            time.Time              `json:"createdAt"`
	UpdatedAt            time.Time              `json:"updatedAt"`
}

// SaveCachedConversations 仅持久化会话轻量目录元数据，不存储消息内容或事件正文。
func (s *SandboxWakeStore) SaveCachedConversations(ctx context.Context, userID, workspaceID string, items []Conversation, now time.Time) error {
	slim := slimCachedConversations(items)
	raw, err := json.Marshal(slim)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
INSERT INTO chat_sandbox_directory_cache (user_id, workspace_id, conversations_json, updated_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id, workspace_id) DO UPDATE
SET conversations_json = EXCLUDED.conversations_json, updated_at = EXCLUDED.updated_at`,
		userID, workspaceID, raw, now)
	return err
}

// UpsertCachedConversations 在事务内按会话 ID 增量合并轻量目录元数据，避免分页覆盖其他页面缓存。
func (s *SandboxWakeStore) UpsertCachedConversations(ctx context.Context, userID, workspaceID string, items []Conversation, now time.Time) error {
	additions := slimCachedConversations(items)
	if len(additions) == 0 {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	existing, _, err := loadCachedConversationsTx(ctx, tx, userID, workspaceID)
	if err != nil {
		return err
	}
	merged := mergeSlimCachedConversations(existing, additions)
	raw, err := json.Marshal(merged)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `
INSERT INTO chat_sandbox_directory_cache (user_id, workspace_id, conversations_json, updated_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id, workspace_id) DO UPDATE
SET conversations_json = EXCLUDED.conversations_json, updated_at = EXCLUDED.updated_at`,
		userID, workspaceID, raw, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RemoveCachedConversations 从轻量目录缓存中批量移除已删除的会话 ID。
func (s *SandboxWakeStore) RemoveCachedConversations(ctx context.Context, userID, workspaceID string, conversationIDs []string, now time.Time) error {
	if len(conversationIDs) == 0 {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	existing, ok, err := loadCachedConversationsTx(ctx, tx, userID, workspaceID)
	if err != nil || !ok {
		return err
	}
	filtered := filterOutConversationIDs(existing, conversationIDs)
	raw, err := json.Marshal(filtered)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `
UPDATE chat_sandbox_directory_cache
SET conversations_json = $3, updated_at = $4
WHERE user_id=$1 AND workspace_id=$2`, userID, workspaceID, raw, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func loadCachedConversationsTx(ctx context.Context, tx pgx.Tx, userID, workspaceID string) ([]Conversation, bool, error) {
	var raw []byte
	err := tx.QueryRow(ctx, `
SELECT conversations_json
FROM chat_sandbox_directory_cache
WHERE user_id=$1 AND workspace_id=$2
FOR UPDATE`, userID, workspaceID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var items []Conversation
	if err = json.Unmarshal(raw, &items); err != nil {
		return nil, false, err
	}
	return items, true, nil
}

// LoadCachedConversations 读取个人会话目录缓存。
func (s *SandboxWakeStore) LoadCachedConversations(ctx context.Context, userID, workspaceID string) ([]Conversation, bool, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT conversations_json FROM chat_sandbox_directory_cache WHERE user_id=$1 AND workspace_id=$2`, userID, workspaceID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var items []Conversation
	if err = json.Unmarshal(raw, &items); err != nil {
		return nil, false, err
	}
	return items, true, nil
}

// SaveCachedProjects 持久化个人项目轻量列表快照。
func (s *SandboxWakeStore) SaveCachedProjects(ctx context.Context, userID, workspaceID string, projectsJSON json.RawMessage, now time.Time) error {
	if len(projectsJSON) == 0 {
		projectsJSON = json.RawMessage(`[]`)
	}
	_, err := s.pool.Exec(ctx, `
INSERT INTO chat_sandbox_directory_cache (user_id, workspace_id, projects_json, updated_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id, workspace_id) DO UPDATE
SET projects_json = EXCLUDED.projects_json, updated_at = EXCLUDED.updated_at`,
		userID, workspaceID, []byte(projectsJSON), now)
	return err
}

// LoadCachedProjects 读取个人项目轻量列表缓存。
func (s *SandboxWakeStore) LoadCachedProjects(ctx context.Context, userID, workspaceID string) (json.RawMessage, bool, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT projects_json FROM chat_sandbox_directory_cache WHERE user_id=$1 AND workspace_id=$2`, userID, workspaceID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return json.RawMessage(raw), true, nil
}

// SaveCachedProjectThreads 持久化指定项目的轻量 Thread/子讨论目录摘要，不含提示词或消息正文。
func (s *SandboxWakeStore) SaveCachedProjectThreads(ctx context.Context, userID, workspaceID, projectID string, threadsJSON json.RawMessage, now time.Time) error {
	if projectID == "" {
		return nil
	}
	slimJSON, err := slimCachedProjectThreadsJSON(threadsJSON)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
INSERT INTO chat_sandbox_directory_cache (user_id, workspace_id, project_threads_json, updated_at)
VALUES ($1, $2, jsonb_build_object($3::text, $4::jsonb), $5)
ON CONFLICT (user_id, workspace_id) DO UPDATE
SET project_threads_json = jsonb_set(COALESCE(chat_sandbox_directory_cache.project_threads_json, '{}'::jsonb), ARRAY[$3::text], $4::jsonb, true),
    updated_at = EXCLUDED.updated_at`,
		userID, workspaceID, projectID, []byte(slimJSON), now)
	return err
}

// LoadCachedProjectThreads 读取指定项目的轻量 Thread/子讨论目录缓存。
func (s *SandboxWakeStore) LoadCachedProjectThreads(ctx context.Context, userID, workspaceID, projectID string) (json.RawMessage, bool, error) {
	if projectID == "" {
		return nil, false, nil
	}
	var raw []byte
	err := s.pool.QueryRow(ctx, `
SELECT project_threads_json -> $3
FROM chat_sandbox_directory_cache
WHERE user_id=$1 AND workspace_id=$2`, userID, workspaceID, projectID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil, false, nil
	}
	return json.RawMessage(raw), true, nil
}

// RemoveCachedProjectThreads 在项目删除或清理后移除对应的子讨论缓存。
func (s *SandboxWakeStore) RemoveCachedProjectThreads(ctx context.Context, userID, workspaceID, projectID string, now time.Time) error {
	if projectID == "" {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
UPDATE chat_sandbox_directory_cache
SET project_threads_json = COALESCE(project_threads_json, '{}'::jsonb) - $3,
    updated_at = $4
WHERE user_id=$1 AND workspace_id=$2`, userID, workspaceID, projectID, now)
	return err
}

func slimCachedConversations(items []Conversation) []Conversation {
	result := make([]Conversation, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		if item.Type != ConversationTypeAgentSession || item.ID == "" {
			continue
		}
		if _, dup := seen[item.ID]; dup {
			continue
		}
		seen[item.ID] = struct{}{}
		result = append(result, slimConversationSummary(item))
	}
	sortCachedConversationsDesc(result)
	if len(result) > maxCachedDirectoryConversations {
		result = result[:maxCachedDirectoryConversations]
	}
	return result
}

func slimConversationSummary(item Conversation) Conversation {
	return Conversation{
		ID:                   item.ID,
		UserID:               item.UserID,
		WorkspaceID:          item.WorkspaceID,
		ProjectID:            item.ProjectID,
		ProjectRole:          item.ProjectRole,
		ParentConversationID: item.ParentConversationID,
		ThreadID:             item.ThreadID,
		Type:                 item.Type,
		Title:                item.Title,
		ActionMode:           item.ActionMode,
		ActionModeRevision:   item.ActionModeRevision,
		AgentBotID:           item.AgentBotID,
		RuntimeID:            item.RuntimeID,
		OriginChannel:        item.OriginChannel,
		Archived:             item.Archived,
		LastMessagePreview:   item.LastMessagePreview,
		CreatedAt:            item.CreatedAt,
		UpdatedAt:            item.UpdatedAt,
	}
}

func mergeSlimCachedConversations(existing, additions []Conversation) []Conversation {
	byID := make(map[string]Conversation, len(existing)+len(additions))
	for _, item := range existing {
		if item.ID != "" {
			byID[item.ID] = slimConversationSummary(item)
		}
	}
	for _, item := range additions {
		if item.ID == "" || item.Type != ConversationTypeAgentSession {
			continue
		}
		prev, ok := byID[item.ID]
		slim := slimConversationSummary(item)
		if ok {
			slim = mergeConversationSummaryFields(prev, slim)
		}
		byID[item.ID] = slim
	}
	merged := make([]Conversation, 0, len(byID))
	for _, item := range byID {
		merged = append(merged, item)
	}
	sortCachedConversationsDesc(merged)
	if len(merged) > maxCachedDirectoryConversations {
		merged = merged[:maxCachedDirectoryConversations]
	}
	return merged
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func mergeConversationSummaryFields(prev, next Conversation) Conversation {
	next.Title = firstNonEmpty(next.Title, prev.Title)
	next.ProjectID = firstNonEmpty(next.ProjectID, prev.ProjectID)
	next.ProjectRole = firstNonEmpty(next.ProjectRole, prev.ProjectRole)
	next.ParentConversationID = firstNonEmpty(next.ParentConversationID, prev.ParentConversationID)
	next.ThreadID = firstNonEmpty(next.ThreadID, prev.ThreadID)
	next.ActionMode = ActionMode(firstNonEmpty(string(next.ActionMode), string(prev.ActionMode)))
	next.AgentBotID = firstNonEmpty(next.AgentBotID, prev.AgentBotID)
	next.RuntimeID = firstNonEmpty(next.RuntimeID, prev.RuntimeID)
	next.OriginChannel = firstNonEmpty(next.OriginChannel, prev.OriginChannel)
	next.LastMessagePreview = firstNonEmpty(next.LastMessagePreview, prev.LastMessagePreview)
	if next.ActionModeRevision == 0 {
		next.ActionModeRevision = prev.ActionModeRevision
	}
	if next.CreatedAt.IsZero() {
		next.CreatedAt = prev.CreatedAt
	}
	if next.UpdatedAt.Before(prev.UpdatedAt) {
		next.UpdatedAt = prev.UpdatedAt
	}
	return next
}

func sortCachedConversationsDesc(items []Conversation) {
	sort.SliceStable(items, func(i, j int) bool {
		if !items[i].UpdatedAt.Equal(items[j].UpdatedAt) {
			return items[i].UpdatedAt.After(items[j].UpdatedAt)
		}
		return items[i].ID < items[j].ID
	})
}

func filterOutConversationIDs(existing []Conversation, removedIDs []string) []Conversation {
	if len(removedIDs) == 0 {
		return existing
	}
	drop := make(map[string]struct{}, len(removedIDs))
	for _, id := range removedIDs {
		if id != "" {
			drop[id] = struct{}{}
		}
	}
	out := make([]Conversation, 0, len(existing))
	for _, item := range existing {
		if _, ok := drop[item.ID]; !ok {
			out = append(out, item)
		}
	}
	return out
}

func slimCachedProjectThreadsJSON(raw json.RawMessage) (json.RawMessage, error) {
	var threads []api.Thread
	if len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &threads); err != nil {
			return nil, err
		}
	}
	slim := make([]slimCachedThread, 0, len(threads))
	for _, th := range threads {
		if th.ID == "" {
			continue
		}
		repos := th.Repositories
		if repos == nil {
			repos = []api.ThreadRepository{}
		}
		slim = append(slim, slimCachedThread{
			ID:                   th.ID,
			WorkspaceID:          th.WorkspaceID,
			ProjectID:            th.ProjectID,
			ParentConversationID: th.ParentConversationID,
			Kind:                 th.Kind,
			Source:               th.Source,
			SourceMessageID:      th.SourceMessageID,
			SourceTurnID:         th.SourceTurnID,
			WorkItemID:           th.WorkItemID,
			Name:                 th.Name,
			Title:                th.Title,
			State:                th.State,
			ReviewStatus:         th.ReviewStatus,
			Archived:             th.Archived,
			ActiveTurnCount:      th.ActiveTurnCount,
			LastTurnStatus:       th.LastTurnStatus,
			RuntimeID:            th.RuntimeID,
			ModelRef:             th.ModelRef,
			Repositories:         repos,
			RootPath:             th.RootPath,
			Revision:             th.Revision,
			CreatedAt:            th.CreatedAt,
			UpdatedAt:            th.UpdatedAt,
		})
	}
	encoded, err := json.Marshal(slim)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(encoded), nil
}

func conversationsFromThreadsJSON(userID, workspaceID, projectID string, raw json.RawMessage) []Conversation {
	var threads []api.Thread
	if len(raw) == 0 || json.Unmarshal(raw, &threads) != nil {
		return nil
	}
	out := make([]Conversation, 0, len(threads))
	for _, th := range threads {
		if th.ID == "" {
			continue
		}
		role := "thread"
		if th.Kind == "discussion" {
			role = "discussion"
		}
		out = append(out, Conversation{
			ID:                   th.ID,
			UserID:               userID,
			WorkspaceID:          workspaceID,
			ProjectID:            projectID,
			ProjectRole:          role,
			ParentConversationID: th.ParentConversationID,
			ThreadID:             th.ID,
			Type:                 ConversationTypeAgentSession,
			Title:                th.Title,
			RuntimeID:            th.RuntimeID,
			CreatedAt:            th.CreatedAt,
			UpdatedAt:            th.UpdatedAt,
		})
	}
	return out
}

func conversationsFromProjectsJSON(userID, workspaceID string, raw json.RawMessage) []Conversation {
	var projects []api.Project
	if len(raw) == 0 || json.Unmarshal(raw, &projects) != nil {
		return nil
	}
	out := make([]Conversation, 0, len(projects))
	for _, project := range projects {
		if project.ID == "" || project.MainConversationID == "" {
			continue
		}
		out = append(out, Conversation{
			ID:          project.MainConversationID,
			UserID:      userID,
			WorkspaceID: workspaceID,
			ProjectID:   project.ID,
			ProjectRole: "main",
			Type:        ConversationTypeAgentSession,
			Title:       project.Name,
			CreatedAt:   project.CreatedAt,
			UpdatedAt:   project.UpdatedAt,
		})
	}
	return out
}
