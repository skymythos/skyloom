package assetlibrary

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func (s *Service) validateMCPNamespace(ctx context.Context, p iam.Principal, value Asset, content json.RawMessage) error {
	if value.Kind != KindMCP {
		return nil
	}
	keys, err := api.MCPEnvironmentKeys(content)
	if err != nil {
		return ErrInvalid
	}
	if len(keys) == 0 {
		return nil
	}
	owners := map[string]string{}
	if err = api.CheckEnvironmentKeyOwnership(owners, value.ID, keys); err != nil {
		return err
	}
	peers, err := s.mcpNamespacePeers(ctx, p, value)
	if err != nil {
		return err
	}
	for _, peer := range peers {
		if peer.ID == value.ID {
			continue
		}
		if err = checkMCPPeerKeys(maps.Clone(owners), peer); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalid, err)
		}
	}
	return nil
}
func checkMCPPeerKeys(owners map[string]string, peer Asset) error {
	if peer.Draft != nil {
		keys, err := api.MCPEnvironmentKeys(peer.Draft.Content)
		if err != nil {
			return err
		}
		if err = api.CheckEnvironmentKeyOwnership(owners, peer.ID, keys); err != nil {
			return err
		}
	}
	for _, release := range peer.Releases {
		keys, err := api.MCPEnvironmentKeys(release.Content)
		if err != nil {
			return err
		}
		if err = api.CheckEnvironmentKeyOwnership(owners, peer.ID, keys); err != nil {
			return err
		}
	}
	return nil
}
func (s *Service) mcpNamespacePeers(ctx context.Context, p iam.Principal, value Asset) ([]Asset, error) {
	filters := []ListRequest{{Scope: ScopePublic, Kind: KindMCP}}
	workspaces := map[string]bool{value.MaintenanceWorkspaceID: true}
	for _, id := range p.WorkspaceIDs {
		workspaces[id] = true
	}
	for _, member := range p.Memberships {
		workspaces[member.WorkspaceID] = true
	}
	for id := range workspaces {
		if id != "" {
			filters = append(filters, ListRequest{Scope: ScopeWorkspace, WorkspaceID: id, Kind: KindMCP})
		}
	}
	peers := []Asset{}
	for _, filter := range filters {
		list, err := s.List(ctx, p, filter)
		if errors.Is(err, ErrForbidden) {
			continue
		}
		if err != nil {
			return nil, err
		}
		peers = append(peers, list...)
	}
	return peers, nil
}

// MCPNamespaceConflict 是不包含变量值的完整键冲突。
type MCPNamespaceConflict = api.EnvironmentKeyConflict
