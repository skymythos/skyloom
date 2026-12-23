package capabilityhttp

import (
	"context"
	"errors"
	"net/http"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type builtinMCPPolicies interface {
	ListBuiltinMCPPolicies(context.Context, iam.Principal) ([]assetlibrary.BuiltinMCPPolicyView, error)
	SaveBuiltinMCPPolicy(context.Context, iam.Principal, assetlibrary.SaveBuiltinMCPPolicyRequest) (assetlibrary.BuiltinMCPPolicyView, error)
}

func (h *Handler) builtinMCPPolicyList(w http.ResponseWriter, r *http.Request) {
	_, principal, ok := h.queryPrincipal(w, r, decode.Spec{})
	if !ok {
		return
	}
	service, ok := h.config.Marketplace.(builtinMCPPolicies)
	if !ok {
		h.unavailable(w, r, "marketplace.asset.unavailable", "Marketplace service is unavailable.")
		return
	}
	views, err := service.ListBuiltinMCPPolicies(r.Context(), principal)
	if err != nil {
		h.marketplaceFailure(w, r, err)
		return
	}
	response.OK(w, r, struct {
		Items []assetlibrary.BuiltinMCPPolicyView `json:"items"`
	}{Items: views})
}

func (h *Handler) builtinMCPPolicySave(w http.ResponseWriter, r *http.Request) {
	savePolicyCommand(h, w, r, func(ctx context.Context, p iam.Principal, req assetlibrary.SaveBuiltinMCPPolicyRequest) (assetlibrary.BuiltinMCPPolicyView, error) {
		service, ok := h.config.Marketplace.(builtinMCPPolicies)
		if !ok {
			return assetlibrary.BuiltinMCPPolicyView{}, errMarketplaceUnavailable
		}
		return service.SaveBuiltinMCPPolicy(ctx, p, req)
	})
}

type mcpAssetPolicies interface {
	GetMCPAssetPolicy(context.Context, iam.Principal, string) (assetlibrary.MCPAssetPolicy, error)
	SaveMCPAssetPolicy(context.Context, iam.Principal, assetlibrary.SaveMCPAssetPolicyRequest) (assetlibrary.MCPAssetPolicy, error)
}

func (h *Handler) mcpAssetPolicyGet(w http.ResponseWriter, r *http.Request) {
	values, principal, ok := h.queryPrincipal(w, r, decode.Spec{Fields: []decode.Field{{Name: "assetId", Required: true}}})
	if !ok {
		return
	}
	service, ok := h.config.Marketplace.(mcpAssetPolicies)
	if !ok {
		h.unavailable(w, r, "marketplace.asset.unavailable", "Marketplace service is unavailable.")
		return
	}
	policy, err := service.GetMCPAssetPolicy(r.Context(), principal, values.String("assetId"))
	if err != nil {
		h.marketplaceFailure(w, r, err)
		return
	}
	response.OK(w, r, policy)
}

func (h *Handler) mcpAssetPolicySave(w http.ResponseWriter, r *http.Request) {
	savePolicyCommand(h, w, r, func(ctx context.Context, p iam.Principal, req assetlibrary.SaveMCPAssetPolicyRequest) (assetlibrary.MCPAssetPolicy, error) {
		service, ok := h.config.Marketplace.(mcpAssetPolicies)
		if !ok {
			return assetlibrary.MCPAssetPolicy{}, errMarketplaceUnavailable
		}
		return service.SaveMCPAssetPolicy(ctx, p, req)
	})
}

var errMarketplaceUnavailable = errors.New("marketplace unavailable")

func savePolicyCommand[Req any, Res any](h *Handler, w http.ResponseWriter, r *http.Request, run func(context.Context, iam.Principal, Req) (Res, error)) {
	principal, ok := h.commandPrincipal(w, r)
	if !ok {
		return
	}
	var request Req
	if !h.json(w, r, &request) {
		return
	}
	out, err := run(r.Context(), principal, request)
	if errors.Is(err, errMarketplaceUnavailable) {
		h.unavailable(w, r, "marketplace.asset.unavailable", "Marketplace service is unavailable.")
		return
	}
	if err != nil {
		h.marketplaceFailure(w, r, err)
		return
	}
	response.OK(w, r, out)
}
