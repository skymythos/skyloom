package workspaceagent

import (
	"context"

	workspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	material "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/material/v1"
)

// ImportConversationMaterial prepares authorized Agent inputs without granting interactive editing control.
func (a *Application) ImportConversationMaterial(ctx context.Context, p identity.Principal, value material.ImportRequest) (material.ImportResult, error) {
	if err := a.authorizeConversationFileEdit(ctx, p, value.WorkspaceID, value.ConversationID); err != nil {
		return material.ImportResult{}, err
	}
	importer, ok := a.workspace.(interface {
		ImportMaterial(context.Context, identity.Principal, material.ImportRequest) (material.ImportResult, error)
	})
	if !ok {
		return material.ImportResult{}, workspace.ErrUnavailable
	}
	return importer.ImportMaterial(ctx, p, value)
}
