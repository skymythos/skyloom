package project

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

// ProjectPreviewFileRootResolver 复用文件面板的项目绑定和 Thread 归档规则。
// 输入已授权的 Workspace、Conversation 与四种文件 scope，输出只读请求使用的已存在目录；
// 例如已绑定项目的 project 返回项目根，未绑定项目或缺失目录返回错误且不创建文件。
func ProjectPreviewFileRootResolver(store ConversationProjects, threads ThreadStore, workspaces *ThreadWorkspace, workspaceRoot string) func(context.Context, string, string, string) (*os.Root, error) {
	handler := &sessionWorkspaceHandler{
		root:               filepath.Clean(workspaceRoot),
		projectDirectories: ProjectDirectoryResolverForStore(store, workspaceRoot),
		threads:            threads,
		threadWorkspaces:   workspaces,
	}
	return func(ctx context.Context, workspaceID, conversationID, scope string) (*os.Root, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !validSessionIdentifier(workspaceID) || !validSessionIdentifier(conversationID) {
			return nil, errors.New("invalid preview session")
		}
		if _, ok := sessionScopes[scope]; !ok {
			return nil, errors.New("invalid preview scope")
		}
		// Binding 是会话存在性与归属的权威；残留 sessions 目录不能恢复已删除会话的预览权限。
		// Thread 记录以 conversations(id) 为外键，已归档 Thread 仍有该绑定。
		if _, err := store.Binding(ctx, workspaceID, conversationID); err != nil {
			return nil, err
		}
		// 文件面板的归档切换是读取权威；openScope 仅固定现有目录，不执行 Prepare。
		root, err := handler.openScope(ctx, workspaceID, conversationID, scope)
		if err != nil {
			return nil, err
		}
		return root, nil
	}
}
