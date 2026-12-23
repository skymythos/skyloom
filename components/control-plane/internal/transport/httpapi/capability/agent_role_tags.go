package capabilityhttp

import (
	"context"
	"net/http"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type agentRoleTags interface {
	ListAgentRoleTags(context.Context, iam.Principal) ([]assetlibrary.AgentRoleTag, error)
	CreateAgentRoleTag(context.Context, iam.Principal, assetlibrary.CreateAgentRoleTagRequest) (assetlibrary.AgentRoleTag, error)
	SaveAgentRoleTag(context.Context, iam.Principal, assetlibrary.SaveAgentRoleTagRequest) (assetlibrary.AgentRoleTag, error)
	DeleteAgentRoleTag(context.Context, iam.Principal, assetlibrary.DeleteAgentRoleTagRequest) error
}

func (h *Handler) roleTagsService(w http.ResponseWriter, r *http.Request) (agentRoleTags, bool) {
	service, ok := h.config.Marketplace.(agentRoleTags)
	if !ok {
		h.unavailable(w, r, "marketplace.asset.unavailable", "Marketplace service is unavailable.")
		return nil, false
	}
	return service, true
}

func handleRoleTagCommand[Req any, Resp any](
	h *Handler,
	w http.ResponseWriter,
	r *http.Request,
	run func(context.Context, agentRoleTags, iam.Principal, Req) (Resp, error),
	respond func(http.ResponseWriter, *http.Request, any),
) {
	principal, ok := h.commandPrincipal(w, r)
	if !ok {
		return
	}
	var request Req
	if !h.json(w, r, &request) {
		return
	}
	service, ok := h.roleTagsService(w, r)
	if !ok {
		return
	}
	result, err := run(r.Context(), service, principal, request)
	if err != nil {
		h.marketplaceFailure(w, r, err)
		return
	}
	respond(w, r, result)
}

func (h *Handler) agentRoleTagList(w http.ResponseWriter, r *http.Request) {
	_, principal, ok := h.queryPrincipal(w, r, decode.Spec{})
	if !ok {
		return
	}
	service, ok := h.roleTagsService(w, r)
	if !ok {
		return
	}
	items, err := service.ListAgentRoleTags(r.Context(), principal)
	if err != nil {
		h.marketplaceFailure(w, r, err)
		return
	}
	response.OK(w, r, struct {
		Items []assetlibrary.AgentRoleTag `json:"items"`
	}{Items: items})
}

func (h *Handler) agentRoleTagCreate(w http.ResponseWriter, r *http.Request) {
	handleRoleTagCommand(
		h,
		w,
		r,
		func(ctx context.Context, s agentRoleTags, p iam.Principal, req assetlibrary.CreateAgentRoleTagRequest) (assetlibrary.AgentRoleTag, error) {
			return s.CreateAgentRoleTag(ctx, p, req)
		},
		response.Created,
	)
}

func (h *Handler) agentRoleTagSave(w http.ResponseWriter, r *http.Request) {
	handleRoleTagCommand(
		h,
		w,
		r,
		func(ctx context.Context, s agentRoleTags, p iam.Principal, req assetlibrary.SaveAgentRoleTagRequest) (assetlibrary.AgentRoleTag, error) {
			return s.SaveAgentRoleTag(ctx, p, req)
		},
		response.OK,
	)
}

func (h *Handler) agentRoleTagDelete(w http.ResponseWriter, r *http.Request) {
	type deletedPayload struct {
		Deleted bool   `json:"deleted"`
		ID      string `json:"id"`
	}
	handleRoleTagCommand(
		h,
		w,
		r,
		func(ctx context.Context, s agentRoleTags, p iam.Principal, req assetlibrary.DeleteAgentRoleTagRequest) (deletedPayload, error) {
			if err := s.DeleteAgentRoleTag(ctx, p, req); err != nil {
				return deletedPayload{}, err
			}
			return deletedPayload{Deleted: true, ID: req.ID}, nil
		},
		response.OK,
	)
}
