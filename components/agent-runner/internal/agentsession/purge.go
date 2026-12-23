package agentsession

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/safepurge"
	"os"
	"path/filepath"
	"strings"
)

// PurgeConversation 清除已被 QuiesceConversation 预留的空闲会话元数据与事件日志。
// 工作目录由调用者的项目所有权边界另行隔离删除；日志清理失败可通过持久标记续作。
func (m *Manager) PurgeConversation(ctx context.Context, workspace, conversationID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.quiescingConversations[key(workspace, conversationID)] || m.conversationRuns[key(workspace, conversationID)] != 0 {
		return errors.New("conversation purge requires quiescence")
	}
	logs, err := m.purgeConversationLogs(ctx, workspace, conversationID)
	if err != nil {
		return err
	}
	root, err := safepurge.Open(filepath.Join(m.cfg.Root, ".agent-sessions"))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	sum := sha256.Sum256([]byte(key(workspace, conversationID)))
	marker := "purge-" + hex.EncodeToString(sum[:]) + ".json"
	if err = mergePurgeLogs(root, marker, logs); err != nil {
		return err
	}
	if err = savePurgeLogs(root, marker, logs); err != nil {
		return err
	}
	if err = m.purgeSidecarRoots(ctx, workspace, conversationID); err != nil {
		return err
	}
	if err = m.forgetPurgeConversation(ctx, workspace, conversationID); err != nil {
		return err
	}
	return deletePurgeLogs(root, marker, logs)
}

func (m *Manager) purgeConversationLogs(ctx context.Context, workspace, conversationID string) (map[string]bool, error) {
	logs := map[string]bool{}
	for _, t := range m.state.Turns {
		if t.WorkspaceID == workspace && t.ConversationID == conversationID {
			logs[filepath.Base(m.turnEventPath(t))] = true
		}
	}
	if m.metadataArchive == nil {
		return logs, nil
	}
	rows, err := m.metadataArchive.QueryContext(ctx, `SELECT payload FROM archived_metadata WHERE kind='turn' AND json_extract(payload,'$.WorkspaceID')=? AND json_extract(payload,'$.ConversationID')=?`, workspace, conversationID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var body []byte
		var t turn
		if err = rows.Scan(&body); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(body, &t); err != nil {
			return nil, err
		}
		logs[filepath.Base(m.turnEventPath(&t))] = true
	}
	return logs, rows.Err()
}

func mergePurgeLogs(root *os.Root, marker string, logs map[string]bool) error {
	raw, err := root.ReadFile(marker)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var prior map[string]bool
	if err = json.Unmarshal(raw, &prior); err != nil {
		return err
	}
	for path := range prior {
		digest := strings.TrimSuffix(strings.TrimPrefix(path, "turn-"), ".ndjson")
		decoded, e := hex.DecodeString(digest)
		if e != nil || len(decoded) != sha256.Size || path != "turn-"+digest+".ndjson" {
			return errors.New("invalid purge log")
		}
		logs[path] = true
	}
	return nil
}

func savePurgeLogs(root *os.Root, marker string, logs map[string]bool) error {
	raw, err := json.Marshal(logs)
	if err != nil {
		return err
	}
	temporary := marker + ".new"
	if info, e := root.Lstat(temporary); e == nil && !info.Mode().IsRegular() {
		return errors.New("unsafe purge receipt")
	} else if e != nil && !errors.Is(e, os.ErrNotExist) {
		return e
	}
	file, err := root.OpenFile(temporary, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(raw)
	syncErr := file.Sync()
	closeErr := file.Close()
	if err = errors.Join(writeErr, syncErr, closeErr); err != nil {
		return err
	}
	if err = root.Rename(temporary, marker); err != nil {
		return err
	}
	return syncAgentPurgeDirectory(root)
}
func syncAgentPurgeDirectory(root *os.Root) error {
	directory, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}

func (m *Manager) forgetPurgeConversation(ctx context.Context, workspace, conversationID string) error {
	if m.metadataArchive != nil {
		if _, err := m.metadataArchive.ExecContext(ctx, `DELETE FROM archived_metadata WHERE json_extract(payload,'$.WorkspaceID')=? AND json_extract(payload,'$.ConversationID')=?`, workspace, conversationID); err != nil {
			return err
		}
	}
	for id, t := range m.state.Turns {
		if t.WorkspaceID == workspace && t.ConversationID == conversationID {
			delete(m.state.Turns, id)
		}
	}
	for id, c := range m.state.Conversations {
		if c.WorkspaceID == workspace && c.ConversationID == conversationID {
			delete(m.state.Conversations, id)
		}
	}
	return m.persistLocked(ctx)
}

// CanPurgeConversation 只读检查进程准入；实际清理仍须重新获得 quiescence。
func (m *Manager) CanPurgeConversation(ctx context.Context, workspace, conversationID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.quiescingConversations[key(workspace, conversationID)] || m.conversationRuns[key(workspace, conversationID)] != 0 {
		return errors.New("conversation is active")
	}
	for _, native := range m.live {
		if native.workspaceID == workspace && native.conversationID == conversationID && native.busy {
			return errors.New("conversation runtime is active")
		}
	}
	return nil
}

func deletePurgeLogs(root *os.Root, marker string, logs map[string]bool) error {
	for path := range logs {
		if err := root.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := root.Remove(marker); err != nil {
		return err
	}
	return syncAgentPurgeDirectory(root)
}
