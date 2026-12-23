package development

import (
	"context"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	projectworkdir "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir/project"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

// developmentDiagnosticDirectory 只允许本用户当前环境的项目或会话，并由既有权威解析目录。
// TLS 的 environmentID 标识环境；Target.ID 按业务 Kind 标识 project 或 conversation。
func developmentDiagnosticDirectory(store *agentconversation.Store, root, owner string, generation uint64) func(context.Context, sandboxdiagnostic.Target) (string, error) {
	return func(ctx context.Context, target sandboxdiagnostic.Target) (string, error) {
		if target.OwnerID != owner || target.Generation != generation {
			return "", errors.New("development diagnostic identity mismatch")
		}
		switch target.Kind {
		case "project":
			return projectDiagnosticDirectory(ctx, store, root, owner, target)
		case "development":
			return conversationDiagnosticDirectory(ctx, store, root, owner, target)
		default:
			return "", errors.New("development diagnostic target kind mismatch")
		}
	}
}

func conversationDiagnosticDirectory(ctx context.Context, store *agentconversation.Store, root, owner string, target sandboxdiagnostic.Target) (string, error) {
	conversation, err := store.Binding(ctx, target.WorkspaceID, target.ID)
	if err != nil {
		return "", err
	}
	if conversation.UserID != owner || conversation.WorkspaceID != target.WorkspaceID || conversation.ID != target.ID {
		return "", errors.New("development diagnostic conversation unavailable")
	}
	directory, err := projectworkdir.ThreadExecutionRootResolver(store, root)(ctx, target.WorkspaceID, target.ID, "")
	if err != nil {
		return "", err
	}
	if directory == "" {
		return "", errors.New("development diagnostic directory unavailable")
	}
	return directory, nil
}

// projectDiagnosticDirectory 支持尚无 Conversation 的项目准备阶段，只读取已落盘的项目目录。
func projectDiagnosticDirectory(ctx context.Context, store *agentconversation.Store, root, owner string, target sandboxdiagnostic.Target) (string, error) {
	project, err := store.ProjectContext(ctx, target.WorkspaceID, target.ID)
	if err != nil {
		return "", err
	}
	if project.Project.UserID != owner || project.Project.WorkspaceID != target.WorkspaceID || project.Project.ID != target.ID || project.Project.Archived {
		return "", errors.New("development diagnostic project unavailable")
	}
	return projectworkdir.ProjectDirectoryResolverForStore(store, root)(ctx, target.WorkspaceID, "", target.ID)
}

func developmentDiagnosticAuthorization(resolve func(context.Context, sandboxdiagnostic.Target) (string, error), owner string) func(context.Context, sandboxdiagnostic.Request) error {
	return func(ctx context.Context, request sandboxdiagnostic.Request) error {
		if request.UserID != owner {
			return errors.New("development diagnostic caller mismatch")
		}
		_, err := resolve(ctx, request.Target)
		return err
	}
}
