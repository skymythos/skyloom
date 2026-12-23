package planningasset

import (
	"context"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// ToolSearchRequest omits Kind because each model-facing tool fixes its own
// asset kind. This prevents a flow.search call from being repurposed to probe
// another catalog.
type ToolSearchRequest struct {
	WorkspaceID string `json:"workspaceId"`
	Query       string `json:"query,omitempty"`
	Limit       int    `json:"limit,omitempty"`
}

type ToolGetRequest struct {
	WorkspaceID string `json:"workspaceId"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Digest      string `json:"digest"`
}

// ToolProjection is a thin adapter over Discovery. It supplies the eight
// independently bindable model-tool operations while keeping authorization,
// latest resolution, exact reads, and error semantics in the deep module.
type ToolProjection struct {
	discovery Discovery
}

func NewToolProjection(discovery Discovery) (*ToolProjection, error) {
	if discovery == nil {
		return nil, ErrInvalidConfig
	}
	return &ToolProjection{discovery: discovery}, nil
}

func (projection *ToolProjection) SearchFlows(ctx context.Context, principal identity.Principal, request ToolSearchRequest) ([]Summary, error) {
	return projection.search(ctx, principal, KindFlow, request)
}

func (projection *ToolProjection) GetFlow(ctx context.Context, principal identity.Principal, request ToolGetRequest) (Detail, error) {
	return projection.get(ctx, principal, KindFlow, request)
}

func (projection *ToolProjection) SearchWorkNodes(ctx context.Context, principal identity.Principal, request ToolSearchRequest) ([]Summary, error) {
	return projection.search(ctx, principal, KindWorkNode, request)
}

func (projection *ToolProjection) GetWorkNode(ctx context.Context, principal identity.Principal, request ToolGetRequest) (Detail, error) {
	return projection.get(ctx, principal, KindWorkNode, request)
}

func (projection *ToolProjection) SearchSkills(ctx context.Context, principal identity.Principal, request ToolSearchRequest) ([]Summary, error) {
	return projection.search(ctx, principal, KindSkill, request)
}

func (projection *ToolProjection) GetSkill(ctx context.Context, principal identity.Principal, request ToolGetRequest) (Detail, error) {
	return projection.get(ctx, principal, KindSkill, request)
}

func (projection *ToolProjection) SearchMCPs(ctx context.Context, principal identity.Principal, request ToolSearchRequest) ([]Summary, error) {
	return projection.search(ctx, principal, KindMCP, request)
}

func (projection *ToolProjection) GetMCP(ctx context.Context, principal identity.Principal, request ToolGetRequest) (Detail, error) {
	return projection.get(ctx, principal, KindMCP, request)
}

func (projection *ToolProjection) search(ctx context.Context, principal identity.Principal, kind Kind, request ToolSearchRequest) ([]Summary, error) {
	if projection == nil || projection.discovery == nil {
		return nil, ErrInvalidConfig
	}
	return projection.discovery.Search(ctx, principal, SearchRequest{WorkspaceID: request.WorkspaceID, Kind: kind, Query: request.Query, Limit: request.Limit})
}

func (projection *ToolProjection) get(ctx context.Context, principal identity.Principal, kind Kind, request ToolGetRequest) (Detail, error) {
	if projection == nil || projection.discovery == nil {
		return Detail{}, ErrInvalidConfig
	}
	return projection.discovery.Get(ctx, principal, GetRequest{WorkspaceID: request.WorkspaceID, Reference: Reference{Kind: kind, Name: request.Name, Version: request.Version, Digest: request.Digest}})
}
