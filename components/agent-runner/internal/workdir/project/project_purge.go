package project

import (
	"context"
	"errors"
	"fmt"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/safepurge"
	"os"
	"path/filepath"
	"strings"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
)

// ProjectPurger 只清理由产品身份确定的默认目录；不从请求接受可删除路径。
type ProjectPurger struct {
	Gate        *ProjectPurgeGate
	Editor      *WorkspaceEditor
	Root        string
	Quiesce     func(context.Context, conversations.ProjectPurgePlan) (func(), error)
	PurgeNative func(context.Context, string, string) error
	PurgeIDE    func(context.Context, string, string) error
	Check       func(context.Context, conversations.ProjectPurgePlan) error
}

func (p *ProjectPurger) Prepare(ctx context.Context, plan conversations.ProjectPurgePlan) error {
	if err := p.validate(ctx, plan); err != nil {
		return err
	}
	if err := p.captureDirectoryIdentities(plan); err != nil {
		return err
	}
	for _, path := range p.paths(plan) {
		isolated := filepath.Join(p.Root, filepath.Dir(path), ".fusion-purge-"+filepath.Base(path))
		if _, err := os.Lstat(isolated); err == nil {
			return fmt.Errorf("%w: purge isolation path already exists", conversations.ErrConflict)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if p.Check != nil {
		return p.Check(ctx, plan)
	}
	return nil
}
func (p *ProjectPurger) validate(ctx context.Context, plan conversations.ProjectPurgePlan) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validPurgePlanIDs(plan); err != nil {
		return err
	}
	if _, err := p.runtimePurgeRoots(plan); err != nil {
		return err
	}
	if !ownedDefaultPurgeRoot(p.Root, plan.Project.RootPath, plan.Project.WorkspaceID, plan.Project.ID) {
		return fmt.Errorf("%w: 仅支持删除系统管理的默认项目目录，显式绑定目录不能验证所有权", conversations.ErrConflict)
	}
	if p.Quiesce == nil || p.PurgeNative == nil || p.PurgeIDE == nil {
		return conversations.ErrUnavailable
	}
	for _, path := range p.paths(plan) {
		if err := purgePathCheck(p.Root, path); err != nil {
			return err
		}
	}
	return nil
}

func (p *ProjectPurger) paths(plan conversations.ProjectPurgePlan) []string {
	ws, id := plan.Project.WorkspaceID, plan.Project.ID
	paths := []string{filepath.Join("projects", ws, id), filepath.Join("threads", ws, id)}
	for _, conversation := range plan.Conversations {
		paths = append(paths, filepath.Join("sessions", ws, conversation), filepath.Join(".fusion", "thread-workspaces", ws, conversation))
	}
	return paths
}

// ReservePurge 在 Store 开启 SQLite 事务前排空文件请求，避免目录身份捕获后再创建目录。
// 调用者持有预约直到 Remove 完成；释放函数可以重复调用。
func (p *ProjectPurger) ReservePurge(ctx context.Context, workspace, project string) (func(), error) {
	if p.Gate == nil {
		return func() {}, ctx.Err()
	}
	return p.Gate.reserve(ctx, workspace, project)
}

// Remove 在调用者持有 ReservePurge 预约时清理目录；不在 SQLite 事务内等待文件准入。
func (p *ProjectPurger) Remove(ctx context.Context, plan conversations.ProjectPurgePlan) error {
	if p.Gate != nil && !p.Gate.reserved(plan.Project.WorkspaceID, plan.Project.ID) {
		return conversations.ErrConflict
	}
	if p.Editor != nil {
		return p.Editor.WithWorkspaceCheckpoint(ctx, func() error { return p.remove(ctx, plan) })
	}
	return p.remove(ctx, plan)
}
func (p *ProjectPurger) remove(ctx context.Context, plan conversations.ProjectPurgePlan) error {
	if err := p.validate(ctx, plan); err != nil {
		return err
	}
	release, err := p.Quiesce(ctx, plan)
	if err != nil {
		return err
	}
	defer release()
	if err = p.cleanRuntimeReplicas(ctx, plan); err != nil {
		return err
	}
	for _, path := range p.paths(plan) {
		if err = p.isolateAndRemove(ctx, path, plan.Directories[path]); err != nil {
			return err
		}
	}
	return p.purgeEditorRecords(ctx, plan)
}

func (p *ProjectPurger) cleanRuntimeReplicas(ctx context.Context, plan conversations.ProjectPurgePlan) error {
	roots, err := p.runtimePurgeRoots(plan)
	if err != nil {
		return err
	}
	for _, id := range plan.Conversations {
		if err := p.PurgeNative(ctx, plan.Project.WorkspaceID, id); err != nil {
			return err
		}
	}
	for _, root := range roots {
		if err := p.PurgeIDE(ctx, plan.Project.WorkspaceID, root); err != nil {
			return err
		}
	}
	return nil
}

func (p *ProjectPurger) purgeEditorRecords(ctx context.Context, plan conversations.ProjectPurgePlan) error {
	if p.Editor == nil {
		return nil
	}
	paths, err := p.runtimePurgeRoots(plan)
	if err != nil {
		return err
	}
	for _, id := range plan.Conversations {
		paths = append(paths, filepath.Join(p.Root, "sessions", plan.Project.WorkspaceID, id))
	}
	return p.Editor.store.PurgeWorkspaceRecords(ctx, paths)
}

// runtimePurgeRoots 对未完成准备的 Thread 只使用产品身份派生目录，不接受任意清理路径。
func (p *ProjectPurger) runtimePurgeRoots(plan conversations.ProjectPurgePlan) ([]string, error) {
	paths := []string{plan.Project.RootPath}
	for _, th := range plan.Threads {
		if th.Kind == "discussion" {
			continue
		}
		if !validSessionIdentifier(th.ID) {
			return nil, conversations.ErrInvalid
		}
		original := filepath.Join(p.Root, "threads", plan.Project.WorkspaceID, plan.Project.ID, th.ID)
		archived := filepath.Join(p.Root, ".fusion", "thread-workspaces", plan.Project.WorkspaceID, th.ID, "archive", "files")
		if th.RootPath != "" && th.RootPath != original && th.RootPath != archived {
			return nil, conversations.ErrConflict
		}
		paths = append(paths, original)
		if th.RootPath == archived {
			paths = append(paths, archived)
		}
	}
	return paths, nil
}

func (p *ProjectPurger) isolateAndRemove(ctx context.Context, relative, expectedIdentity string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := purgePathCheck(p.Root, relative); err != nil {
		return err
	}
	base, err := safepurge.Open(p.Root)
	if err != nil {
		return err
	}
	defer func() { _ = base.Close() }()
	parent, err := safepurge.OpenDirectory(base, filepath.Dir(relative))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = parent.Close() }()
	name := filepath.Base(relative)
	isolated := ".fusion-purge-" + name
	if err = isolatePurgeDirectory(parent, name, isolated, expectedIdentity); err != nil {
		return err
	}
	if err = verifyIsolatedDirectory(parent, isolated, expectedIdentity); err != nil {
		return err
	}
	if err = safepurge.RemoveDirectory(parent, isolated, func(info os.FileInfo) bool { return objectIdentity(info) == expectedIdentity }); err != nil {
		return err
	}
	return safepurge.Sync(parent)
}

// 父目录句柄固定后仅操作 basename，避免祖先重命名把清理导向另一个目录。
func isolatePurgeDirectory(parent *os.Root, name, isolated, expectedIdentity string) error {
	source, err := parent.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !source.IsDir() || source.Mode()&os.ModeSymlink != 0 || objectIdentity(source) != expectedIdentity {
		return conversations.ErrInvalid
	}
	if _, err = parent.Lstat(isolated); err == nil {
		return fmt.Errorf("%w: purge isolation already exists while source remains", conversations.ErrConflict)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err = parent.Rename(name, isolated); err != nil {
		return err
	}
	return safepurge.Sync(parent)
}

func purgePathCheck(base, relative string) error {
	if filepath.IsAbs(relative) || relative == "." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return conversations.ErrInvalid
	}
	current := base
	for part := range strings.SplitSeq(relative, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return conversations.ErrInvalid
		}
	}
	return nil
}

func (p *ProjectPurger) captureDirectoryIdentities(plan conversations.ProjectPurgePlan) error {
	if plan.Directories == nil {
		return conversations.ErrInvalid
	}
	base, err := safepurge.Open(p.Root)
	if err != nil {
		return err
	}
	defer func() { _ = base.Close() }()
	for _, path := range p.paths(plan) {
		identity, e := purgeDirectoryIdentity(base, path)
		if e != nil {
			return e
		}
		plan.Directories[path] = identity
	}
	return nil
}
func purgeDirectoryIdentity(base *os.Root, relative string) (string, error) {
	parent, err := safepurge.OpenDirectory(base, filepath.Dir(relative))
	if errors.Is(err, os.ErrNotExist) {
		return "missing", nil
	}
	if err != nil {
		return "", err
	}
	defer func() { _ = parent.Close() }()
	info, err := parent.Lstat(filepath.Base(relative))
	if errors.Is(err, os.ErrNotExist) {
		return "missing", nil
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", conversations.ErrInvalid
	}
	return objectIdentity(info), nil
}
func verifyIsolatedDirectory(parent *os.Root, name, expected string) error {
	info, err := parent.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || objectIdentity(info) != expected {
		return fmt.Errorf("%w: isolated purge directory identity changed", conversations.ErrConflict)
	}
	return nil
}

func validPurgePlanIDs(plan conversations.ProjectPurgePlan) error {
	if !validSessionIdentifier(plan.Project.WorkspaceID) || !validSessionIdentifier(plan.Project.ID) {
		return conversations.ErrInvalid
	}
	for _, id := range plan.Conversations {
		if !validSessionIdentifier(id) {
			return conversations.ErrInvalid
		}
	}
	return nil
}

func ownedDefaultPurgeRoot(root, path, workspace, project string) bool {
	return filepath.IsAbs(root) && filepath.Clean(root) == root && path == filepath.Join(root, "projects", workspace, project)
}
