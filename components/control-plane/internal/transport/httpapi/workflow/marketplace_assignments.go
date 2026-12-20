package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	workflowartifact "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/authoring/artifact"
	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
)

// ValidateMarketplaceSources 防止通过 Marketplace 另一个正式保存口绕过执行库的 Employee 来源约束。
func (h *Handler) ValidateMarketplaceSources(ctx context.Context, p iam.Principal, asset assetlibrary.Asset, workspace string, content json.RawMessage) error {
	ctx = iam.WithPrincipal(ctx, p)
	var previous json.RawMessage
	if asset.Draft != nil && asset.MaintenanceWorkspaceID == workspace {
		previous = asset.Draft.Content
	}
	var err error
	switch asset.Kind {
	case assetlibrary.KindWorkNode:
		err = h.validateMarketplaceStage(ctx, workspace, previous, content)
	case assetlibrary.KindFlow:
		err = h.validateMarketplaceFlow(ctx, workspace, previous, content)
	}
	if errors.Is(err, authz.ErrForbidden) {
		return assetlibrary.ErrForbidden
	}
	if err != nil {
		return fmt.Errorf("%w: %w", assetlibrary.ErrInvalid, err)
	}
	return nil
}

func (h *Handler) validateMarketplaceStage(ctx context.Context, workspace string, _, content json.RawMessage) error {
	current, err := workflowartifact.ParseDraftWorkNode(content)
	if err != nil {
		return err
	}
	return h.validateStageSource(ctx, workspace, current.Spec)
}

func (h *Handler) validateMarketplaceFlow(ctx context.Context, workspace string, previous, content json.RawMessage) error {
	current, err := workflowartifact.ParseDraftFlow(content)
	if err != nil {
		return err
	}
	old := map[string]flowspec.WorkNode{}
	if len(previous) > 0 {
		before, err := workflowartifact.ParseDraftFlow(previous)
		if err != nil {
			return err
		}
		for _, node := range before.Spec.WorkNodes {
			old[node.ID] = node
		}
	}
	for _, node := range current.Spec.WorkNodes {
		if err = h.validateFlowNode(ctx, workspace, node, old); err != nil {
			return err
		}
	}
	return nil
}
