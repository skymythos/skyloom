package project

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
)

// DevelopmentProjectRootResolver 为个人开发机解析规范项目目录，并拒绝跨越符号链接。
// 空 requestedRoot 创建默认项目目录；显式路径须已存在。已取消请求返回 ctx.Err()，不修改目录。
func DevelopmentProjectRootResolver(workspaceRoot string) func(context.Context, string, string, string) (string, error) {
	return func(ctx context.Context, workspaceID, projectID, requestedRoot string) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if !validSessionIdentifier(workspaceID) || !validSessionIdentifier(projectID) {
			return "", errors.New("invalid project identity")
		}
		base := filepath.Join(workspaceRoot, "projects", workspaceID)
		candidate := strings.TrimSpace(requestedRoot)
		create := candidate == ""
		if candidate == "" {
			candidate = filepath.Join(base, projectID)
		}
		return prepareDevelopmentProjectDirectory(base, candidate, create)
	}
}

// ProjectDirectoryResolverForStore 依据会话绑定和项目事实解析目录，并拒绝越界路径。
func ProjectDirectoryResolverForStore(store ConversationProjects, workspaceRoot string) ProjectDirectoryResolver {
	return func(ctx context.Context, workspaceID, conversationID, requestedProjectID string) (string, error) {
		if conversationID == "" && requestedProjectID != "" {
			if err := verifyProjectFileScope(ctx, workspaceID, requestedProjectID, ""); err != nil {
				return "", err
			}
			project, err := store.ProjectContext(ctx, workspaceID, requestedProjectID)
			if err != nil {
				return "", err
			}
			return prepareDevelopmentProjectDirectory(filepath.Join(workspaceRoot, "projects", workspaceID), project.Project.RootPath, false)
		}
		binding, bindingErr := store.Binding(ctx, workspaceID, conversationID)
		if bindingErr != nil && !errors.Is(bindingErr, conversations.ErrNotFound) {
			return "", bindingErr
		}
		projectID := requestedProjectID
		newConversation := errors.Is(bindingErr, conversations.ErrNotFound)
		if !newConversation {
			if requestedProjectID != "" && binding.ProjectID != requestedProjectID {
				return "", conversations.ErrConflict
			}
			projectID = binding.ProjectID
		}
		if err := verifyProjectFileScope(ctx, workspaceID, projectID, conversationID); err != nil {
			return "", err
		}
		if projectID == "" {
			return "", nil
		}
		if directory, found, err := threadDirectory(ctx, store, workspaceRoot, workspaceID, conversationID); found {
			return directory, err
		}
		project, err := store.ProjectContext(ctx, workspaceID, projectID)
		if err != nil {
			return "", err
		}
		if newConversation && project.Project.Archived {
			return "", conversations.ErrConflict
		}
		return prepareDevelopmentProjectDirectory(filepath.Join(workspaceRoot, "projects", workspaceID), project.Project.RootPath, false)
	}
}

// ProjectIDERootResolver 保留旧会话目录，并拒绝为只读 Thread 启动编辑器。
func ProjectIDERootResolver(store ConversationProjects, workspaceRoot string) ProjectDirectoryResolver {
	projects := ThreadExecutionRootResolver(store, workspaceRoot)
	return func(ctx context.Context, workspaceID, conversationID, requestedProjectID string) (string, error) {
		binding, err := store.Binding(ctx, workspaceID, conversationID)
		if err != nil {
			return "", err
		}
		if requestedProjectID != "" && requestedProjectID != binding.ProjectID {
			return "", conversations.ErrConflict
		}
		if binding.ProjectID == "" {
			root := filepath.Join(workspaceRoot, sessionBase(workspaceID, conversationID))
			if err := rejectSymbolicLinks(workspaceRoot, root); err != nil {
				return "", err
			}
			return root, nil
		}
		root, err := projects(ctx, workspaceID, conversationID, requestedProjectID)
		return root, err
	}
}

// prepareDevelopmentProjectDirectory returns the canonical directory only after
// creating the product roots needed by files and clone operations. The lexical
// and resolved checks together prevent a stored or symlinked path from escaping
// the current Workspace's mounted project root.
func prepareDevelopmentProjectDirectory(base, candidate string, create bool) (string, error) {
	base = filepath.Clean(base)
	candidate = filepath.Clean(candidate)
	if !filepath.IsAbs(base) || !filepath.IsAbs(candidate) || !pathWithinDirectory(base, candidate) || base == candidate {
		return "", errors.New("project directory is outside the authorized root")
	}
	workspaceRoot := filepath.Dir(filepath.Dir(base))
	root, err := os.OpenRoot(workspaceRoot)
	if err != nil {
		return "", err
	}
	defer root.Close()
	relative, err := filepath.Rel(workspaceRoot, candidate)
	if err != nil || relative == "." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", errors.New("project directory is outside runtime root")
	}
	if err = secureProjectPath(root, relative, create); err != nil {
		return "", err
	}
	resolvedBase, err := filepath.EvalSymlinks(base)
	if err != nil {
		return "", err
	}
	resolvedCandidate, err := filepath.EvalSymlinks(candidate)
	if err != nil || !pathWithinDirectory(resolvedBase, resolvedCandidate) || resolvedBase == resolvedCandidate {
		return "", errors.New("project directory escapes authorized root")
	}
	return resolvedCandidate, nil
}

func secureProjectPath(root *os.Root, relative string, create bool) error {
	current := ""
	for _, part := range strings.Split(relative, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, err := root.Lstat(current)
		if errors.Is(err, fs.ErrNotExist) && create {
			if err = root.Mkdir(current, 0o750); err != nil && !errors.Is(err, fs.ErrExist) {
				return err
			}
			info, err = root.Lstat(current)
		}
		if err != nil || !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
			return errors.New("unsafe project directory")
		}
	}
	return nil
}

func pathWithinDirectory(base, candidate string) bool {
	relative, err := filepath.Rel(base, candidate)
	return err == nil && relative != "." && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) && !filepath.IsAbs(relative)
}

func rejectSymbolicLinks(base, candidate string) error {
	relative, err := filepath.Rel(base, candidate)
	if err != nil || (relative != "." && !pathWithinDirectory(base, candidate)) {
		return errors.New("project directory is outside the authorized root")
	}
	current := base
	for _, part := range strings.FieldsFunc(relative, func(r rune) bool { return r == filepath.Separator }) {
		current = filepath.Join(current, part)
		info, statErr := os.Lstat(current)
		if statErr != nil {
			return statErr
		}
		if info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
			return errors.New("unsafe project directory")
		}
	}
	info, err := os.Lstat(base)
	if err != nil || info.Mode()&fs.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("unsafe project root")
	}
	return nil
}

// ConversationProjects 只提供目录解析所需的绑定和项目事实；工作目录不拥有会话存储。
type ConversationProjects interface {
	Binding(context.Context, string, string) (api.Conversation, error)
	ProjectContext(context.Context, string, string) (api.ProjectContext, error)
}
