package project

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/state"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/safefs"
	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

// WorkspaceEditor 持有根文件API的 owner 锁；多个会话指向同一物理项目时共享回执。
// mu 只串行 API 文件动作；Agent、终端和 IDE 可以同时访问业务文件。
type WorkspaceEditor struct {
	mu         sync.Mutex
	store      *state.Store
	owner      *os.File
	generation uint64
	now        func() time.Time
	closed     bool
}

// OpenWorkspaceEditor 取得根文件 API 的 owner 锁并打开持久回执。
func OpenWorkspaceEditor(ctx context.Context, root string, generation uint64) (*WorkspaceEditor, error) {
	if !filepath.IsAbs(root) || generation == 0 {
		return nil, errors.New("workspace editor identity is required")
	}
	directory := filepath.Join(root, ".fusion", "workspace-edit-state")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, err
	}
	metadata, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer func() { _ = metadata.Close() }()
	owner, err := metadata.OpenFile("owner.lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(owner.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return nil, errors.Join(err, owner.Close())
	}
	store, err := state.OpenContext(ctx, directory)
	if err != nil {
		return nil, errors.Join(err, owner.Close())
	}
	editor := &WorkspaceEditor{store: store, owner: owner, generation: generation, now: time.Now}
	if err = store.RecoverWorkspaceFiles(ctx, editor.now()); err != nil {
		return nil, errors.Join(err, store.Close(), owner.Close())
	}
	if safefs.HasEphemeralInodes(root) {
		if err = rebindEphemeralWorkspaceResources(ctx, store, root); err != nil {
			return nil, errors.Join(err, store.Close(), owner.Close())
		}
	}
	return editor, nil
}

func rebindEphemeralWorkspaceResources(ctx context.Context, store *state.Store, root string) error {
	canonicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	return store.RebindEphemeralWorkspaceResources(ctx, func(target string) (string, bool) {
		canonical, opened, openErr := openWorkspaceRoot(target)
		if openErr != nil {
			return "", false
		}
		defer func() { _ = opened.Close() }()
		if canonical != target || !pathWithin(canonicalRoot, canonical) {
			return "", false
		}
		info, statErr := opened.Stat(".")
		if statErr != nil || !info.IsDir() {
			return "", false
		}
		return objectIdentity(info), true
	}, workspaceSourceFence)
}

func (e *WorkspaceEditor) Store() *state.Store { return e.store }

// Close 等待所有已获准文件操作返回后才释放 owner。调用方先关闭 HTTP 服务。
func (e *WorkspaceEditor) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
	return errors.Join(e.store.Close(), e.owner.Close())
}

func (e *WorkspaceEditor) control(ctx context.Context, resource state.WorkspaceResource, holder string, value workspaceedit.ControlRequest, action string) (workspaceedit.Control, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return workspaceedit.Control{}, errors.New("workspace editor closed")
	}
	if err := e.store.RegisterWorkspaceResource(ctx, resource); err != nil {
		return workspaceedit.Control{}, err
	}
	return workspaceedit.Control{}, &state.WorkspaceEditError{Code: "control_not_required"}
}
