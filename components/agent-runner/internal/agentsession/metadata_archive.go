package agentsession

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	_ "modernc.org/sqlite"
)

const maxRetainedConversations = 512

func openMetadataArchive(ctx context.Context, root string) (*sql.DB, error) {
	path := filepath.Join(root, ".agent-sessions", "metadata-archive.sqlite3")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		info, err := os.Lstat(path + suffix)
		if err == nil && (!info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0) {
			return nil, errors.New("unsafe agent session metadata archive")
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, err = db.ExecContext(ctx, `PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA busy_timeout=5000;
 CREATE TABLE IF NOT EXISTS archived_metadata(kind TEXT NOT NULL, identity TEXT NOT NULL, payload BLOB NOT NULL, PRIMARY KEY(kind,identity));`)
	if err == nil {
		err = os.Chmod(path, 0600)
	}
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return db, nil
}

type archivedMetadata struct {
	kind, identity string
	value          any
}

// compactMetadataLocked 将过期 Turn 去重记录和不活跃会话移出热快照。
// SQLite 先确认归档再移除内存项；JSON 写入失败仍能从旧快照或归档找回记录。
// 例如第 513 个完成 Turn → 保留最近 512 个，旧 Turn 仍返回 replay_expired，不会重新执行。
func (m *Manager) compactMetadataLocked(ctx context.Context) error {
	if m.metadataArchive == nil {
		return nil
	}
	entries := m.metadataArchiveEntries()
	if len(entries) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	tx, err := m.metadataArchive.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, entry := range entries {
		payload, marshalErr := json.Marshal(entry.value)
		if marshalErr != nil {
			return marshalErr
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO archived_metadata(kind,identity,payload) VALUES(?,?,?) ON CONFLICT(kind,identity) DO UPDATE SET payload=excluded.payload", entry.kind, entry.identity, payload); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.kind == "turn" {
			delete(m.state.Turns, entry.identity)
		} else {
			delete(m.state.Conversations, entry.identity)
		}
	}
	return nil
}

func (m *Manager) metadataArchiveEntries() []archivedMetadata {
	entries := []archivedMetadata{}
	protected := map[string]bool{}
	for id, t := range m.state.Turns {
		if t.Status == "pruned" {
			entries = append(entries, archivedMetadata{"turn", id, t})
		} else {
			protected[key(t.WorkspaceID, t.ConversationID, t.MemberID)] = true
		}
	}
	for id := range m.live {
		protected[id] = true
	}
	var candidates []string
	for id := range m.state.Conversations {
		if !protected[id] {
			candidates = append(candidates, id)
		}
	}
	sort.Strings(candidates)
	excess := min(len(candidates), max(0, len(m.state.Conversations)-maxRetainedConversations))
	for _, id := range candidates[:excess] {
		entries = append(entries, archivedMetadata{"conversation", id, m.state.Conversations[id]})
	}
	return entries
}

func (m *Manager) archivedMetadata(ctx context.Context, kind, identity string, target any) (bool, error) {
	if m.metadataArchive == nil {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var payload []byte
	err := m.metadataArchive.QueryRowContext(ctx, "SELECT payload FROM archived_metadata WHERE kind=? AND identity=?", kind, identity).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err = json.Unmarshal(payload, target); err != nil {
		return false, fmt.Errorf("decode archived session metadata: %w", err)
	}
	return true, nil
}

func (m *Manager) lookupTurnLocked(ctx context.Context, identity string) (*turn, error) {
	if value := m.state.Turns[identity]; value != nil {
		return value, nil
	}
	var archived turn
	found, err := m.archivedMetadata(ctx, "turn", identity, &archived)
	if !found || err != nil {
		return nil, err
	}
	archived.Events = []agentbotv1.Event{{Sequence: 1, Kind: "failed", ErrorCode: "replay_expired", Text: "Completed Turn event history has expired"}}
	return &archived, nil
}

func (m *Manager) lookupConversationLocked(ctx context.Context, identity string) (*conversation, error) {
	if value := m.state.Conversations[identity]; value != nil {
		return value, nil
	}
	var archived conversation
	found, err := m.archivedMetadata(ctx, "conversation", identity, &archived)
	if !found || err != nil {
		return nil, err
	}
	m.state.Conversations[identity] = &archived
	return &archived, nil
}
