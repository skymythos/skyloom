package managed

import (
	"context"
	"path"
	"strings"
	"sync"
)

const defaultSandboxWorkDir = "/workspace/repo"

type workDirLocks struct {
	mu    sync.Mutex
	locks map[string]chan struct{}
}

func newWorkDirLocks() *workDirLocks {
	return &workDirLocks{locks: make(map[string]chan struct{})}
}

func (l *workDirLocks) channelFor(key string) chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	ch := l.locks[key]
	if ch == nil {
		ch = make(chan struct{}, 1)
		l.locks[key] = ch
	}
	return ch
}

func (l *workDirLocks) withLock(ctx context.Context, key string, fn func() NodeResult) NodeResult {
	if l == nil || key == "" {
		return fn()
	}
	ch := l.channelFor(key)
	select {
	case ch <- struct{}{}:
		defer func() { <-ch }()
		return fn()
	case <-ctx.Done():
		return NodeResult{State: string(StateFailed), Error: ctx.Err().Error()}
	}
}

func nodeWorkspaceLockKey(spec RunSpec, node NodeSpec) string {
	if node.ChildTask != nil {
		return ""
	}
	defaultDir := defaultSandboxWorkDir
	gitRoot := ""
	if spec.Git != nil && strings.TrimSpace(spec.Git.RepositoryURL) != "" {
		gitRoot = path.Clean(firstNonEmpty(spec.Git.WorkspacePath, defaultSandboxWorkDir))
		defaultDir = gitRoot
	}
	dir := path.Clean(firstNonEmpty(node.WorkDir, defaultDir))
	if gitRoot != "" && (dir == gitRoot || strings.HasPrefix(dir, gitRoot+"/")) {
		return gitRoot
	}
	return dir
}
