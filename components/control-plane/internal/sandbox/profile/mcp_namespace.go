package environmentconfig

import (
	"context"
	"errors"
	"fmt"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

// ValidateMCPNamespace 只比较所选 MCP 的结构化完整变量键，Skill 显式共享不受限制。
func (s *Service) ValidateMCPNamespace(ctx context.Context, p iam.Principal, workspaceID string, refs []automation.CapabilityRef) error {
	assets := map[string]bool{}
	for _, ref := range refs {
		if ref.Kind == "mcp" {
			assets[ref.AssetID] = true
		}
	}
	if len(assets) < 2 {
		return nil
	}
	owners := map[string]string{}
	for _, ref := range refs {
		if ref.Kind != "mcp" {
			continue
		}
		keys, err := s.mcpNamespaceKeys(ctx, p, workspaceID, ref)
		if err != nil {
			return err
		}
		if err = api.CheckEnvironmentKeyOwnership(owners, ref.AssetID, keys); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalid, err)
		}
	}
	return nil
}
func (s *Service) mcpNamespaceKeys(ctx context.Context, p iam.Principal, workspaceID string, ref automation.CapabilityRef) ([]string, error) {
	template, err := s.GetTemplate(ctx, p, ArtifactMCP, ref.AssetID, ref.Version, workspaceID)
	if errors.Is(err, ErrNotFound) && s.mcpSource == nil {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	keys, err := api.MCPEnvironmentKeys(template.Content)
	if err != nil {
		return nil, ErrInvalid
	}
	return keys, nil
}
func (s *Service) validateCapabilityNamespaces(ctx context.Context, p iam.Principal, workspace string, capabilities []Capability) error {
	refs := []automation.CapabilityRef{}
	for _, capability := range capabilities {
		if capability.Kind != "mcp" {
			continue
		}
		ref, err := automation.ParseCapabilityRef(capability.Ref)
		if err != nil {
			return ErrInvalid
		}
		refs = append(refs, ref)
	}
	return s.ValidateMCPNamespace(ctx, p, workspace, refs)
}
