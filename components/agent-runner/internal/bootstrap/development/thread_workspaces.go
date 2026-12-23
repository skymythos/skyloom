package development

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	projectide "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/ide/project"
)

type threadIDEQuiescer interface {
	QuiesceWorkspace(context.Context, string, string, bool) (func(), error)
}

type threadNativeQuiescer interface {
	QuiesceConversation(context.Context, string, string) (func(), error)
}

func threadWorkspaceQuiesce(ide threadIDEQuiescer, native threadNativeQuiescer) func(context.Context, string, string, bool) (func(), error) {
	return func(ctx context.Context, workspace, root string, discard bool) (func(), error) {
		releaseIDE, err := ide.QuiesceWorkspace(ctx, workspace, root, discard)
		if err != nil {
			if errors.Is(err, projectide.ErrWorkspaceBusy) || errors.Is(err, projectide.ErrWorkspaceDirty) {
				err = errors.Join(agentconversation.ErrConflict, err)
			}
			return nil, err
		}
		releaseNative, err := native.QuiesceConversation(ctx, workspace, filepath.Base(root))
		if err != nil {
			releaseIDE()
			return nil, err
		}
		return func() { releaseNative(); releaseIDE() }, nil
	}
}
