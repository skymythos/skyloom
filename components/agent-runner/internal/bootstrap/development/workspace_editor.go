package development

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/project"
)

// openDevelopmentEditor 保留个人开发机的目录所有权和编辑收执恢复；进程直接运行在 Sandbox 内。
func openDevelopmentEditor(ctx context.Context, root string, generation uint64) (*project.WorkspaceEditor, error) {
	editor, err := project.OpenWorkspaceEditor(ctx, root, generation)
	if err != nil {
		return nil, err
	}
	if err = editor.Store().InvalidateWorkspaceGrants(ctx); err != nil {
		return nil, errors.Join(err, editor.Close())
	}
	if _, _, err = prepareDevelopmentThreadRoots(root); err != nil {
		return nil, errors.Join(err, editor.Close())
	}
	return editor, nil
}

func prepareDevelopmentThreadRoots(root string) (string, string, error) {
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil || canonical != root {
		return "", "", errors.New("workspace root must be canonical")
	}
	threadRoot := filepath.Join(root, "threads")
	archiveRoot := filepath.Join(root, ".fusion", "thread-workspaces")
	for _, name := range []string{filepath.Join(root, ".fusion"), threadRoot, archiveRoot} {
		if err = os.Mkdir(name, 0o700); err != nil && !os.IsExist(err) {
			return "", "", err
		}
		info, statErr := os.Lstat(name)
		if statErr != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", "", errors.New("thread storage must be a real directory")
		}
	}
	return threadRoot, archiveRoot, nil
}

func closeDevelopmentEditor(editor *project.WorkspaceEditor) {
	if err := editor.Close(); err != nil {
		slog.Error("close workspace editor", "error", err)
	}
}
