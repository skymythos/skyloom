package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// UpsertCachedProject 在事务内按项目 ID 增量更新或插入个人项目缓存，保留同作用域其他项目。
func (s *SandboxWakeStore) UpsertCachedProject(ctx context.Context, userID, workspaceID string, projectJSON json.RawMessage, now time.Time) error {
	projectID := extractJSONObjectID(projectJSON)
	if projectID == "" {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	items, ok, err := loadCachedProjectsTx(ctx, tx, userID, workspaceID)
	if err != nil {
		return err
	}
	if !ok {
		return insertInitialCachedProjectsTx(ctx, tx, userID, workspaceID, []json.RawMessage{projectJSON}, now)
	}
	merged := upsertRawProjectSlice(items, projectID, projectJSON)
	if err = writeCachedProjectsTx(ctx, tx, userID, workspaceID, merged, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RemoveCachedProject 在事务内按项目 ID 移除已删除或永久清理的项目缓存。
func (s *SandboxWakeStore) RemoveCachedProject(ctx context.Context, userID, workspaceID, projectID string, now time.Time) error {
	if projectID == "" {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	items, ok, err := loadCachedProjectsTx(ctx, tx, userID, workspaceID)
	if err != nil || !ok {
		return err
	}
	filtered := removeRawProjectFromSlice(items, projectID)
	if err = writeCachedProjectsTx(ctx, tx, userID, workspaceID, filtered, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// UpsertCachedProjectThread 在事务内增量更新或追加项目的轻量 Thread 目录缓存。
func (s *SandboxWakeStore) UpsertCachedProjectThread(ctx context.Context, userID, workspaceID, projectID string, threadJSON json.RawMessage, now time.Time) error {
	if projectID == "" {
		return nil
	}
	incoming, err := singleSlimCachedThread(threadJSON)
	if err != nil || incoming.ID == "" {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	items, rowExists, err := loadCachedProjectThreadsTx(ctx, tx, userID, workspaceID, projectID)
	if err != nil {
		return err
	}
	merged := upsertSlimThreadSlice(items, incoming)
	encoded, err := json.Marshal(merged)
	if err != nil {
		return err
	}
	if !rowExists {
		return insertInitialProjectThreadsTx(ctx, tx, userID, workspaceID, projectID, encoded, now)
	}
	if err = writeCachedProjectThreadsTx(ctx, tx, userID, workspaceID, projectID, encoded, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RenameCachedProjectThread 在事务内更新已缓存子讨论的显示名称，保持未命中时无副作用。
func (s *SandboxWakeStore) RenameCachedProjectThread(ctx context.Context, userID, workspaceID, projectID, threadID, title string, now time.Time) error {
	if projectID == "" || threadID == "" {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	items, rowExists, err := loadCachedProjectThreadsTx(ctx, tx, userID, workspaceID, projectID)
	if err != nil || !rowExists || len(items) == 0 {
		return err
	}
	if !renameSlimThreadInSlice(items, threadID, title, now) {
		return nil
	}
	encoded, err := json.Marshal(items)
	if err != nil {
		return err
	}
	if err = writeCachedProjectThreadsTx(ctx, tx, userID, workspaceID, projectID, encoded, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func extractJSONObjectID(raw json.RawMessage) string {
	var header struct {
		ID string `json:"id"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &header) != nil {
		return ""
	}
	return header.ID
}

func upsertRawProjectSlice(items []json.RawMessage, projectID string, projectJSON json.RawMessage) []json.RawMessage {
	out := make([]json.RawMessage, 0, len(items)+1)
	replaced := false
	for _, item := range items {
		if extractJSONObjectID(item) == projectID {
			out = append(out, projectJSON)
			replaced = true
			continue
		}
		out = append(out, item)
	}
	if !replaced {
		out = append(out, projectJSON)
	}
	return out
}

func removeRawProjectFromSlice(items []json.RawMessage, projectID string) []json.RawMessage {
	out := make([]json.RawMessage, 0, len(items))
	for _, item := range items {
		if extractJSONObjectID(item) != projectID {
			out = append(out, item)
		}
	}
	return out
}

func singleSlimCachedThread(threadJSON json.RawMessage) (slimCachedThread, error) {
	if len(threadJSON) == 0 || string(threadJSON) == "null" {
		return slimCachedThread{}, nil
	}
	slimJSON, err := slimCachedProjectThreadsJSON(json.RawMessage("[" + string(threadJSON) + "]"))
	if err != nil {
		return slimCachedThread{}, err
	}
	var items []slimCachedThread
	if err = json.Unmarshal(slimJSON, &items); err != nil || len(items) == 0 {
		return slimCachedThread{}, err
	}
	return items[0], nil
}

func upsertSlimThreadSlice(items []slimCachedThread, incoming slimCachedThread) []slimCachedThread {
	out := make([]slimCachedThread, 0, len(items)+1)
	replaced := false
	for _, item := range items {
		if item.ID == incoming.ID {
			out = append(out, incoming)
			replaced = true
			continue
		}
		out = append(out, item)
	}
	if !replaced {
		out = append(out, incoming)
	}
	return out
}

func renameSlimThreadInSlice(items []slimCachedThread, threadID, title string, now time.Time) bool {
	for i := range items {
		if items[i].ID != threadID {
			continue
		}
		items[i].Title = title
		items[i].UpdatedAt = now
		return true
	}
	return false
}

func loadCachedProjectsTx(ctx context.Context, tx pgx.Tx, userID, workspaceID string) ([]json.RawMessage, bool, error) {
	var raw []byte
	err := tx.QueryRow(ctx, `
SELECT projects_json
FROM chat_sandbox_directory_cache
WHERE user_id=$1 AND workspace_id=$2
FOR UPDATE`, userID, workspaceID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return []json.RawMessage{}, true, nil
	}
	var items []json.RawMessage
	if err = json.Unmarshal(raw, &items); err != nil {
		return nil, false, err
	}
	return items, true, nil
}

func insertInitialCachedProjectsTx(ctx context.Context, tx pgx.Tx, userID, workspaceID string, items []json.RawMessage, now time.Time) error {
	raw, err := json.Marshal(items)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `
INSERT INTO chat_sandbox_directory_cache (user_id, workspace_id, projects_json, updated_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id, workspace_id) DO UPDATE
SET projects_json = EXCLUDED.projects_json, updated_at = EXCLUDED.updated_at`,
		userID, workspaceID, raw, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func writeCachedProjectsTx(ctx context.Context, tx pgx.Tx, userID, workspaceID string, items []json.RawMessage, now time.Time) error {
	raw, err := json.Marshal(items)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
UPDATE chat_sandbox_directory_cache
SET projects_json = $3, updated_at = $4
WHERE user_id=$1 AND workspace_id=$2`, userID, workspaceID, raw, now)
	return err
}

func loadCachedProjectThreadsTx(ctx context.Context, tx pgx.Tx, userID, workspaceID, projectID string) ([]slimCachedThread, bool, error) {
	var raw []byte
	err := tx.QueryRow(ctx, `
SELECT project_threads_json -> $3
FROM chat_sandbox_directory_cache
WHERE user_id=$1 AND workspace_id=$2
FOR UPDATE`, userID, workspaceID, projectID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return []slimCachedThread{}, true, nil
	}
	var items []slimCachedThread
	if err = json.Unmarshal(raw, &items); err != nil {
		return nil, false, err
	}
	return items, true, nil
}

func insertInitialProjectThreadsTx(ctx context.Context, tx pgx.Tx, userID, workspaceID, projectID string, encoded []byte, now time.Time) error {
	if _, err := tx.Exec(ctx, `
INSERT INTO chat_sandbox_directory_cache (user_id, workspace_id, project_threads_json, updated_at)
VALUES ($1, $2, jsonb_build_object($3::text, $4::jsonb), $5)
ON CONFLICT (user_id, workspace_id) DO UPDATE
SET project_threads_json = jsonb_set(COALESCE(chat_sandbox_directory_cache.project_threads_json, '{}'::jsonb), ARRAY[$3::text], $4::jsonb, true),
    updated_at = EXCLUDED.updated_at`,
		userID, workspaceID, projectID, encoded, now); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func writeCachedProjectThreadsTx(ctx context.Context, tx pgx.Tx, userID, workspaceID, projectID string, encoded []byte, now time.Time) error {
	_, err := tx.Exec(ctx, `
UPDATE chat_sandbox_directory_cache
SET project_threads_json = jsonb_set(COALESCE(project_threads_json, '{}'::jsonb), ARRAY[$3::text], $4::jsonb, true),
    updated_at = $5
WHERE user_id=$1 AND workspace_id=$2`, userID, workspaceID, projectID, encoded, now)
	return err
}
