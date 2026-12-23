package capabilityhttp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	workflowartifact "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/authoring/artifact"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
)

type marketplaceCreateRequest struct {
	Kind        assetlibrary.Kind  `json:"kind"`
	Name        string             `json:"name"`
	DisplayName string             `json:"displayName"`
	Content     json.RawMessage    `json:"content"`
	Scope       assetlibrary.Scope `json:"scope,omitempty"`
	WorkspaceID string             `json:"workspaceId,omitempty"`
}

type marketplaceReleaseView struct {
	assetlibrary.Release
	PublishedByDisplayName string `json:"publishedByDisplayName,omitempty"`
}

type marketplaceAssetView struct {
	assetlibrary.Asset
	AuthorDisplayName    string                   `json:"authorDisplayName,omitempty"`
	UpdatedByDisplayName string                   `json:"updatedByDisplayName,omitempty"`
	Releases             []marketplaceReleaseView `json:"releases"`
}

type marketplaceSaveRequest struct {
	TargetScope      assetlibrary.Scope `json:"targetScope,omitempty"`
	WorkspaceID      string             `json:"workspaceId,omitempty"`
	DisplayName      string             `json:"displayName,omitempty"`
	AssetID          string             `json:"assetId"`
	Scope            assetlibrary.Scope `json:"scope"`
	Content          json.RawMessage    `json:"content"`
	ExpectedRevision uint64             `json:"expectedRevision"`
}

func marketplaceCreate(h *Handler, w http.ResponseWriter, r *http.Request) {
	principal, ok := h.commandPrincipal(w, r)
	if !ok || h.config.Marketplace == nil {
		if ok {
			h.unavailable(w, r, "marketplace.asset.unavailable", "Marketplace service is unavailable.")
		}
		return
	}
	var q marketplaceCreateRequest
	if !h.json(w, r, &q) {
		return
	}
	if q.Scope != "" && !q.Scope.Valid() {
		h.invalid(w, r)
		return
	}
	if !h.agentHubContent(w, r, q.Kind, q.Content) {
		return
	}
	if !h.templateAssignment(w, r, principal, assetlibrary.Asset{Kind: q.Kind, Scope: q.Scope}, q.WorkspaceID, q.Content) {
		return
	}
	value, err := h.config.Marketplace.Create(r.Context(), principal, assetlibrary.CreateRequest{SaveCurrent: true, Kind: q.Kind, Name: q.Name, DisplayName: q.DisplayName, Content: q.Content, Scope: q.Scope, WorkspaceID: q.WorkspaceID})
	if err != nil {
		marketplaceFailure(h, w, r, err)
		return
	}
	response.Created(w, r, assetlibrary.PublicAsset(value))
}

func marketplaceList(h *Handler, w http.ResponseWriter, r *http.Request) {
	values, page, principal, ok := h.listQuery(w, r, decode.Spec{Fields: []decode.Field{{Name: "scope", Required: true}, {Name: "workspaceId"}, {Name: "kind"}}})
	if !ok || h.config.Marketplace == nil {
		if ok {
			h.unavailable(w, r, "marketplace.asset.unavailable", "Marketplace service is unavailable.")
		}
		return
	}
	scope := assetlibrary.Scope(values.String("scope"))
	if scope == assetlibrary.ScopeWorkspace {
		if _, err := authz.RequireWorkspace(r.Context(), values.String("workspaceId")); err != nil {
			h.authFailure(w, r, err)
			return
		}
	}
	items, err := h.config.Marketplace.List(r.Context(), principal, assetlibrary.ListRequest{Scope: scope, Kind: assetlibrary.Kind(values.String("kind")), WorkspaceID: values.String("workspaceId")})
	if err != nil {
		marketplaceFailure(h, w, r, err)
		return
	}
	items = agentHubAssets(items)
	views, err := marketplaceViews(h, r.Context(), pageSlice(items, page))
	if err != nil {
		h.operationFailed(w, r, "marketplace.publisher_lookup_failed", "Marketplace publisher names are unavailable.")
		return
	}
	response.List(w, r, http.StatusOK, views, len(items))
}

func marketplaceGet(h *Handler, w http.ResponseWriter, r *http.Request) {
	values, principal, ok := h.queryPrincipal(w, r, decode.Spec{Fields: []decode.Field{{Name: "assetId", Required: true}}})
	if !ok || h.config.Marketplace == nil {
		if ok {
			h.unavailable(w, r, "marketplace.asset.unavailable", "Marketplace service is unavailable.")
		}
		return
	}
	value, err := h.config.Marketplace.Get(r.Context(), principal, values.String("assetId"))
	if err != nil {
		marketplaceFailure(h, w, r, err)
		return
	}
	if value.Kind == assetlibrary.KindAgent && !assetlibrary.IsManagedRoleAsset(value) {
		marketplaceFailure(h, w, r, assetlibrary.ErrNotFound)
		return
	}
	views, err := marketplaceViews(h, r.Context(), []assetlibrary.Asset{value})
	if err != nil {
		h.operationFailed(w, r, "marketplace.publisher_lookup_failed", "Marketplace publisher names are unavailable.")
		return
	}
	response.OK(w, r, views[0])
}

// marketplaceViews 在资源权限检查完成后，仅查询本次返回页引用的用户。
// 身份不存在或已删除时名称保持缺省；查询失败则交由调用方返回失败，避免伪装成未知用户。
func marketplaceViews(h *Handler, ctx context.Context, assets []assetlibrary.Asset) ([]marketplaceAssetView, error) {
	names, err := resolveMarketplacePublisherNames(h, ctx, assets)
	if err != nil {
		return nil, err
	}
	views := make([]marketplaceAssetView, 0, len(assets))
	for _, asset := range assets {
		view := marketplaceAssetView{
			Asset:                asset,
			AuthorDisplayName:    names[asset.AuthorUserID],
			UpdatedByDisplayName: names[asset.UpdatedBy],
			Releases:             make([]marketplaceReleaseView, 0, len(asset.Releases)),
		}
		for _, release := range asset.Releases {
			view.Releases = append(view.Releases, marketplaceReleaseView{Release: release, PublishedByDisplayName: names[release.PublishedBy]})
		}
		views = append(views, view)
	}
	return views, nil
}

func resolveMarketplacePublisherNames(h *Handler, ctx context.Context, assets []assetlibrary.Asset) (map[string]string, error) {
	ids := make(map[string]struct{})
	for _, asset := range assets {
		if asset.AuthorUserID != "" {
			ids[asset.AuthorUserID] = struct{}{}
		}
		if asset.UpdatedBy != "" {
			ids[asset.UpdatedBy] = struct{}{}
		}
		if asset.Draft != nil && asset.Draft.UpdatedBy != "" {
			ids[asset.Draft.UpdatedBy] = struct{}{}
		}
		for _, release := range asset.Releases {
			if release.PublishedBy != "" {
				ids[release.PublishedBy] = struct{}{}
			}
		}
	}
	if len(ids) == 0 || h.config.PublisherNames == nil {
		return map[string]string{}, nil
	}
	userIDs := make([]string, 0, len(ids))
	for id := range ids {
		userIDs = append(userIDs, id)
	}
	return h.config.PublisherNames.ResolveDisplayNames(ctx, userIDs)
}

func marketplaceSave(h *Handler, w http.ResponseWriter, r *http.Request) {
	principal, ok := h.commandPrincipal(w, r)
	if !ok || h.config.Marketplace == nil {
		if ok {
			h.unavailable(w, r, "marketplace.asset.unavailable", "Marketplace service is unavailable.")
		}
		return
	}
	var q marketplaceSaveRequest
	if !h.json(w, r, &q) {
		return
	}
	asset, allowed := h.agentHubMutationTarget(w, r, principal, q.AssetID)
	if !allowed {
		return
	}
	if !h.agentHubContent(w, r, asset.Kind, q.Content) {
		return
	}
	if !h.templateAssignment(w, r, principal, asset, q.WorkspaceID, q.Content) {
		return
	}
	value, err := h.config.Marketplace.SaveDraft(r.Context(), principal, assetlibrary.SaveDraftRequest{SaveCurrent: true, TargetScope: q.TargetScope, WorkspaceID: q.WorkspaceID, DisplayName: q.DisplayName, AssetID: q.AssetID, Scope: q.Scope, Content: q.Content, ExpectedRevision: q.ExpectedRevision})
	if err != nil {
		marketplaceFailure(h, w, r, err)
		return
	}
	response.OK(w, r, assetlibrary.PublicAsset(value))
}

func marketplaceReleaseMutation[Req any](h *Handler, w http.ResponseWriter, r *http.Request, assetID func(Req) string, workspaceOf func(Req, assetlibrary.Asset) string, apply func(context.Context, iam.Principal, Req) (assetlibrary.Asset, error)) {
	principal, ok := h.commandPrincipal(w, r)
	if !ok || h.config.Marketplace == nil {
		if ok {
			h.unavailable(w, r, "marketplace.asset.unavailable", "Marketplace service is unavailable.")
		}
		return
	}
	var q Req
	if !h.json(w, r, &q) {
		return
	}
	asset, allowed := h.agentHubMutationTarget(w, r, principal, assetID(q))
	if !allowed {
		return
	}
	if !h.templateAssignment(w, r, principal, asset, workspaceOf(q, asset), assetDraftContent(asset)) {
		return
	}
	value, err := apply(r.Context(), principal, q)
	if err != nil {
		marketplaceFailure(h, w, r, err)
		return
	}
	response.Created(w, r, assetlibrary.PublicAsset(value))
}

func marketplacePromote(h *Handler, w http.ResponseWriter, r *http.Request) {
	marketplaceReleaseMutation(h, w, r, func(q assetlibrary.PromoteRequest) string { return q.AssetID }, func(q assetlibrary.PromoteRequest, _ assetlibrary.Asset) string { return q.WorkspaceID }, h.config.Marketplace.Promote)
}

func marketplacePublish(h *Handler, w http.ResponseWriter, r *http.Request) {
	marketplaceReleaseMutation(h, w, r, func(q assetlibrary.PublishRequest) string { return q.AssetID }, func(_ assetlibrary.PublishRequest, asset assetlibrary.Asset) string {
		return asset.MaintenanceWorkspaceID
	}, h.config.Marketplace.Publish)
}

func marketplaceDeleteDraft(h *Handler, w http.ResponseWriter, r *http.Request) {
	principal, ok := h.commandPrincipal(w, r)
	if !ok || h.config.Marketplace == nil {
		if ok {
			h.unavailable(w, r, "marketplace.asset.unavailable", "Marketplace service is unavailable.")
		}
		return
	}
	var q assetlibrary.LifecycleRequest
	if !h.json(w, r, &q) {
		return
	}
	q.DeleteSaved = true
	if err := h.config.Marketplace.DeleteDraft(r.Context(), principal, q); err != nil {
		marketplaceFailure(h, w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"deleted": true})
}

func marketplaceDiscardDraft(h *Handler, w http.ResponseWriter, r *http.Request) {
	if h.config.Marketplace == nil {
		h.unavailable(w, r, "marketplace.asset.unavailable", "Marketplace service is unavailable.")
		return
	}
	marketplaceLifecycleMutation(h, w, r, h.config.Marketplace.DiscardDraft)
}

func marketplaceUnpublish(h *Handler, w http.ResponseWriter, r *http.Request) {
	if h.config.Marketplace == nil {
		h.unavailable(w, r, "marketplace.asset.unavailable", "Marketplace service is unavailable.")
		return
	}
	marketplaceLifecycleMutation(h, w, r, h.config.Marketplace.Unpublish)
}

func marketplaceLifecycleMutation(h *Handler, w http.ResponseWriter, r *http.Request, mutate func(context.Context, iam.Principal, assetlibrary.LifecycleRequest) (assetlibrary.Asset, error)) {
	principal, ok := h.commandPrincipal(w, r)
	if !ok || h.config.Marketplace == nil {
		if ok {
			h.unavailable(w, r, "marketplace.asset.unavailable", "Marketplace service is unavailable.")
		}
		return
	}
	var q assetlibrary.LifecycleRequest
	if !h.json(w, r, &q) {
		return
	}
	value, err := mutate(r.Context(), principal, q)
	if err != nil {
		marketplaceFailure(h, w, r, err)
		return
	}
	response.OK(w, r, assetlibrary.PublicAsset(value))
}

var marketplaceErrorRules = []response.ErrorRule{
	response.Rule(assetlibrary.ErrNotFound, 404, "marketplace.asset.not_found", "The Marketplace Asset was not found."),
	response.Rule(assetlibrary.ErrRevisionConflict, 409, "marketplace.asset.revision_conflict", "The Marketplace Asset has changed since it was loaded."),
	response.Rule(assetlibrary.ErrNameExists, 409, "marketplace.asset.name_exists", "A Marketplace Asset with that name already exists."),
	response.Rule(assetlibrary.ErrStaleScope, 409, "marketplace.asset.stale_scope", "The Marketplace Asset authority has moved."),
	response.Rule(assetlibrary.ErrVersionExists, 409, "marketplace.asset.version_exists", "That Marketplace Asset version already exists."),
	response.Rule(assetlibrary.ErrInvalidAgentCard, 400, "marketplace.agent_card.invalid", "The Agent asset content is not a valid A2A v1.0 Agent Card."),
}

func marketplaceFailure(h *Handler, w http.ResponseWriter, r *http.Request, err error) {
	if conflict, ok := errors.AsType[*assetlibrary.MCPNamespaceConflict](err); ok {
		response.Failure(w, r, response.Fault{Status: 400, Code: "marketplace.mcp.variable_key_conflict", Info: conflict.Error(), Data: conflict})
		return
	}
	if packageFailure(w, r, err) {
		return
	}
	if errors.Is(err, assetlibrary.ErrForbidden) {
		h.authFailure(w, r, authz.ErrForbidden)
		return
	}
	if errors.Is(err, mcpendpoint.ErrRejected) {
		response.Failure(w, r, response.Fault{Status: 400, Code: "marketplace.mcp.endpoint_rejected", Info: err.Error()})
		return
	}
	if errors.Is(err, assetlibrary.ErrInvalid) || errors.Is(err, assetlibrary.ErrInvalidTransition) {
		if errors.Is(err, workflowartifact.ErrInvalid) || errors.Is(err, stageregistry.ErrInvalid) || errors.Is(err, flowregistry.ErrInvalid) {
			response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "http.invalid_request", Info: "The template definition does not match the WorkNode or Flow contract."})
			return
		}
		h.invalid(w, r)
		return
	}
	response.WriteMappedError(w, r, err, response.Fault{Status: http.StatusInternalServerError, Code: "marketplace.asset.operation_failed", Info: "Marketplace Asset operation failed."}, marketplaceErrorRules...)
}
