package project

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/safepurge"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// PurgeWorkspace 清除已获得 quiescence 的项目 IDE 缓存、设置及历史代次文件。
func (host *Host) PurgeWorkspace(ctx context.Context, workspaceID, root string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	host.mu.Lock()
	reserved := host.quiescing[projectIDEKey(host.generation, workspaceID, root)]
	host.mu.Unlock()
	if !reserved {
		return ErrWorkspaceBusy
	}
	directory, err := safepurge.Open(host.runtimeRoot)
	if err != nil {
		return err
	}
	defer func() { _ = directory.Close() }()
	entries, err := safepurge.ReadDir(directory)
	if err != nil {
		return err
	}
	digest := sha256.Sum256([]byte(workspaceID + "\x00" + filepath.Clean(root)))
	stable := "p-" + hex.EncodeToString(digest[:12])
	for _, entry := range entries {
		if !purgeIDEStateMatches(entry.Name(), stable, workspaceID, root) {
			continue
		}
		if err = removeIDEState(directory, entry.Name()); err != nil {
			return err
		}
	}
	return syncIDEPurgeDirectory(directory)
}

func purgeIDEStateMatches(name, stable, workspaceID, root string) bool {
	if name == stable {
		return true
	}
	if !strings.HasPrefix(name, "g") {
		return false
	}
	generationText, _, ok := strings.Cut(strings.TrimPrefix(name, "g"), "-")
	if !ok {
		return false
	}
	generation, err := strconv.ParseUint(generationText, 10, 64)
	return err == nil && name == projectIDEKey(generation, workspaceID, root)
}
func removeIDEState(directory *os.Root, name string) error {
	info, err := directory.Lstat(name)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("unsafe project IDE purge directory")
	}
	return safepurge.RemoveDirectory(directory, name, nil)
}

func syncIDEPurgeDirectory(root *os.Root) error {
	directory, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(directory.Sync(), directory.Close())
}

// CanPurgeWorkspace 只读检查是否存在编辑器/预览准入；不关闭客户端或改写文件。
func (host *Host) CanPurgeWorkspace(ctx context.Context, workspace, root string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	host.mu.Lock()
	defer host.mu.Unlock()
	key := projectIDEKey(host.generation, workspace, root)
	if host.closing || host.quiescing[key] || host.previewActive[key] != 0 {
		return ErrWorkspaceBusy
	}
	instance := host.instances[key]
	if instance != nil && (instance.process == nil || instance.active != 0) {
		return ErrWorkspaceBusy
	}
	return nil
}
