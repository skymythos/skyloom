package agentsession

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/safepurge"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

// createSidecarRoot 与清理共用锁，防止旧尝试删掉同请求新建目录所依赖的归属索引。
func (m *Manager) createSidecarRoot(input api.SidecarRunRequest) (string, error) {
	m.sidecarCleanupMu.Lock()
	defer m.sidecarCleanupMu.Unlock()
	if err := m.reserveSidecarScope(input); err != nil {
		return "", err
	}
	scope := sidecarScope{input.WorkspaceID, input.ConversationID, input.RequestID}
	root := filepath.Join(m.cfg.Root, ".agent-sidecars", scope.directory())
	if err := os.Mkdir(root, 0700); err != nil {
		return "", err
	}
	return root, nil
}

// reserveSidecarScope 在创建临时目录之前持久保存归属；目录内标记丢失仍可按父会话回收。
func (m *Manager) reserveSidecarScope(input api.SidecarRunRequest) error {
	scope := sidecarScope{input.WorkspaceID, input.ConversationID, input.RequestID}
	path := filepath.Join(m.cfg.Root, ".agent-sidecar-scopes")
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	managerRoot, err := safepurge.Open(m.cfg.Root)
	if err != nil {
		return err
	}
	syncErr := safepurge.Sync(managerRoot)
	_ = managerRoot.Close()
	if syncErr != nil {
		return syncErr
	}
	root, err := safepurge.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	raw, _ := json.Marshal(scope)
	temporary, err := os.CreateTemp(path, ".scope-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temporary.Name()) }()
	_, writeErr := temporary.Write(raw)
	if err = errors.Join(writeErr, temporary.Sync(), temporary.Close()); err != nil {
		return err
	}
	if err = m.publishSidecarScope(path, temporary.Name(), scope); err != nil {
		return err
	}
	return safepurge.Sync(root)
}

func (m *Manager) publishSidecarScope(path, temporary string, scope sidecarScope) error {
	err := os.Link(temporary, filepath.Join(path, scope.directory()+".json"))
	if !errors.Is(err, os.ErrExist) {
		return err
	}
	existing, err := m.indexedSidecarScope(scope.directory())
	if err != nil {
		return err
	}
	if existing != scope {
		return errors.New("sidecar scope changed")
	}
	return nil
}

func (m *Manager) indexedSidecarScope(name string) (sidecarScope, error) {
	var scope sidecarScope
	root, err := safepurge.Open(filepath.Join(m.cfg.Root, ".agent-sidecar-scopes"))
	if err != nil {
		return scope, err
	}
	defer func() { _ = root.Close() }()
	raw, err := root.ReadFile(name + ".json")
	if err != nil {
		return scope, err
	}
	if json.Unmarshal(raw, &scope) != nil || scope.directory() != name {
		return scope, errors.New("invalid sidecar scope index")
	}
	return scope, nil
}

func (m *Manager) removeSidecarRoot(path string) error {
	m.sidecarCleanupMu.Lock()
	defer m.sidecarCleanupMu.Unlock()
	if err := os.RemoveAll(path); err != nil {
		return err
	}
	parent, err := safepurge.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	syncErr := safepurge.Sync(parent)
	_ = parent.Close()
	if syncErr != nil {
		return syncErr
	}
	return m.removeSidecarScope(filepath.Base(path))
}

func (m *Manager) removeSidecarScope(name string) error {
	root, err := safepurge.Open(filepath.Join(m.cfg.Root, ".agent-sidecar-scopes"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err = root.Remove(name + ".json"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return safepurge.Sync(root)
}

// purgeSidecarScopeIndexes 清理目录已被上次尝试删除、但索引删除尚未提交的恢复记录。
func (m *Manager) purgeSidecarScopeIndexes(workspace, conversation string) error {
	path := filepath.Join(m.cfg.Root, ".agent-sidecar-scopes")
	entries, err := os.ReadDir(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := strings.TrimSuffix(entry.Name(), ".json")
		scope, e := m.indexedSidecarScope(name)
		if e != nil {
			continue
		}
		if scope.WorkspaceID != workspace || scope.ConversationID != conversation {
			continue
		}
		_, e = os.Lstat(filepath.Join(m.cfg.Root, ".agent-sidecars", name))
		if errors.Is(e, os.ErrNotExist) {
			if e = m.removeSidecarScope(name); e != nil {
				return e
			}
		} else if e != nil {
			return e
		}
	}
	return nil
}
