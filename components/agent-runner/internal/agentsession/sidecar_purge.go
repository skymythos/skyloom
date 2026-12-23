package agentsession

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/safepurge"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"log/slog"
	"os"
	"path/filepath"
)

const sidecarScopeMarker = ".fusion-agent-sidecar-scope.json"

type sidecarScope struct {
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
	RequestID      string `json:"requestId"`
}

func (s sidecarScope) directory() string {
	sum := sha256.Sum256([]byte(s.WorkspaceID + "\x00" + s.ConversationID + "\x00" + s.RequestID))
	return hex.EncodeToString(sum[:])
}
func writeSidecarScope(path string, input agentbotv1.SidecarRunRequest) error {
	root, err := safepurge.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	raw, err := json.Marshal(sidecarScope{WorkspaceID: input.WorkspaceID, ConversationID: input.ConversationID, RequestID: input.RequestID})
	if err != nil {
		return err
	}
	file, err := root.OpenFile(sidecarScopeMarker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(raw)
	if err = errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	return safepurge.Sync(root)
}
func readSidecarScope(parent *os.Root, name string) (sidecarScope, os.FileInfo, error) {
	var scope sidecarScope
	root, err := safepurge.OpenDirectory(parent, name)
	if err != nil {
		return scope, nil, err
	}
	defer func() { _ = root.Close() }()
	identity, err := root.Stat(".")
	if err != nil {
		return scope, nil, err
	}
	raw, err := root.ReadFile(sidecarScopeMarker)
	if err != nil {
		return scope, nil, errors.New("sidecar cleanup ownership cannot be verified")
	}
	if json.Unmarshal(raw, &scope) != nil || scope.directory() != name {
		return scope, nil, errors.New("invalid sidecar cleanup ownership")
	}
	return scope, identity, nil
}
func (m *Manager) sidecarPurgeDirectories(workspace, conversationID string) ([]string, error) {
	base, err := safepurge.Open(filepath.Join(m.cfg.Root, ".agent-sidecars"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = base.Close() }()
	entries, err := safepurge.ReadDir(base)
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, entry := range entries {
		if !isSidecarDirectory(entry) {
			continue
		}
		scope, _, e := readSidecarScope(base, entry.Name())
		if e != nil {
			scope, e = m.indexedSidecarScope(entry.Name())
		}
		if e != nil {
			slog.Warn("保留无法识别归属的旧 Sidecar 目录", "directory", entry.Name())
			continue
		}
		if scope.WorkspaceID == workspace && scope.ConversationID == conversationID {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}
func isSidecarDirectory(entry os.DirEntry) bool {
	decoded, err := hex.DecodeString(entry.Name())
	return err == nil && len(decoded) == sha256.Size
}
func (m *Manager) purgeSidecarRoots(ctx context.Context, workspace, conversationID string) error {
	m.sidecarCleanupMu.Lock()
	defer m.sidecarCleanupMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	names, err := m.sidecarPurgeDirectories(workspace, conversationID)
	if err != nil {
		return err
	}
	if len(names) == 0 {
		return m.purgeSidecarScopeIndexes(workspace, conversationID)
	}
	base, err := safepurge.Open(filepath.Join(m.cfg.Root, ".agent-sidecars"))
	if err != nil {
		return err
	}
	defer func() { _ = base.Close() }()
	for _, name := range names {
		scope, identity, e := readSidecarScope(base, name)
		if e != nil {
			if _, statErr := base.Lstat(name); errors.Is(statErr, os.ErrNotExist) {
				continue
			}
		}
		if e != nil {
			scope, e = m.indexedSidecarScope(name)
			if e != nil {
				return e
			}
			identity, e = base.Lstat(name)
			if e != nil {
				return e
			}
		}
		if scope.WorkspaceID != workspace || scope.ConversationID != conversationID {
			return errors.New("sidecar scope changed")
		}
		if err = safepurge.RemoveDirectory(base, name, func(info os.FileInfo) bool { return os.SameFile(identity, info) }); err != nil {
			return err
		}
		if err = safepurge.Sync(base); err != nil {
			return err
		}
		if err = m.removeSidecarScope(name); err != nil {
			return err
		}
	}
	return errors.Join(safepurge.Sync(base), m.purgeSidecarScopeIndexes(workspace, conversationID))
}

func (m *Manager) authorizeConversation(ctx context.Context, workspace, conversation string) error {
	if m.cfg.AuthorizeConversation == nil {
		return nil
	}
	return m.cfg.AuthorizeConversation(ctx, workspace, conversation)
}
