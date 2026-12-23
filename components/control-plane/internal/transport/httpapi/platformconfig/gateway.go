package platformconfighttp

import (
	"net/http"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

type gatewayModel struct {
	IsDefault           bool                     `json:"isDefault,omitempty"`
	PreferredRuntimeID  string                   `json:"preferredRuntimeId,omitempty"`
	DefaultRuntimeID    string                   `json:"defaultRuntimeId,omitempty"`
	GatewayID           string                   `json:"gatewayId,omitempty"`
	GatewayName         string                   `json:"gatewayName,omitempty"`
	LogicalName         string                   `json:"logicalName"`
	ProviderID          string                   `json:"providerId"`
	ModelID             string                   `json:"modelId"`
	IconBrand           string                   `json:"iconBrand,omitempty"`
	Protocol            runnerv1.ModelProtocol   `json:"protocol,omitempty"`
	SupportedProtocols  []runnerv1.ModelProtocol `json:"supportedProtocols,omitempty"`
	BaseURL             string                   `json:"baseUrl,omitempty"`
	EmbeddingDimension  int                      `json:"embeddingDimension,omitempty"`
	ContextWindowTokens int                      `json:"contextWindowTokens,omitempty"`
	MaxOutputTokens     int                      `json:"maxOutputTokens,omitempty"`
	InputModalities     []string                 `json:"inputModalities,omitempty"`
	Pricing             llmcost.Prices           `json:"pricing,omitempty"`
	// GatewayBaseURL 是凭据所属网关的地址，与模型端点覆盖 BaseURL 分开投影。
	GatewayBaseURL string `json:"gatewayBaseUrl,omitempty"`
}
type gatewayProjection struct {
	Enabled         *bool                    `json:"enabled,omitempty"`
	ID              string                   `json:"id"`
	Source          llmgateway.GatewaySource `json:"source,omitempty"`
	SourceGatewayID string                   `json:"sourceGatewayId,omitempty"`
	Name            string                   `json:"name"`
	BaseURL         string                   `json:"baseUrl"`
	CatalogType     string                   `json:"catalogType,omitempty"`
	Protocols       []runnerv1.ModelProtocol `json:"protocols,omitempty"`
	Models          []gatewayModel           `json:"models"`
	Revision        uint64                   `json:"revision"`
}
type saveGatewayRequest struct {
	Gateway          gatewayProjection `json:"gateway"`
	ExpectedRevision uint64            `json:"expectedRevision"`
}

func (h *Handler) gateway(w http.ResponseWriter, r *http.Request, operation string) {
	if h.config.LLMGateways == nil {
		h.unavailable(w, r, "gateway")
		return
	}
	platform := !strings.HasPrefix(operation, "workspace-") && operation != "model/list-available" && operation != "user-llm-credential/status"
	if _, ok := h.principal(w, r, platform); !ok {
		return
	}
	switch operation {
	case "llm-gateway/key-management", "llm-gateway/key-management/verify", "llm-gateway/key-management/save":
		h.gatewayKeyManagement(w, r, operation)
	case "model/list-available":
		h.modelList(w, r)
	case "llm-gateway/get", "embedding-gateway/get":
		h.gatewayGet(w, r, operation == "embedding-gateway/get")
	case "llm-gateway/delete":
		var input llmgateway.DeleteGatewayRequest
		if !h.json(w, r, &input) {
			return
		}
		err := h.config.LLMGateways.Delete(r.Context(), input)
		h.writeGateway(w, r, struct{}{}, err)
	case "llm-gateway/save", "embedding-gateway/save":
		h.gatewaySave(w, r, operation == "embedding-gateway/save")
	case "embedding-gateway/options":
		h.embeddingOptions(w, r)
	case "embedding-gateway/save-connection":
		h.embeddingSaveConnection(w, r)
	case "llm-gateway/discover-models", "embedding-gateway/discover-models":
		h.gatewayDiscover(w, r, operation == "embedding-gateway/discover-models")
	case "embedding-gateway/probe":
		var input llmgateway.ProbeEmbeddingRequest
		if !h.json(w, r, &input) {
			return
		}
		value, err := h.config.LLMGateways.ProbeEmbedding(r.Context(), input)
		if err != nil {
			h.gatewayFailure(w, r, err)
			return
		}
		response.OK(w, r, value)
	case "user-llm-credential/status":
		values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId"}, {Name: "gatewayId"}, {Name: "page"}, {Name: "size"}}})
		if err != nil {
			h.invalid(w, r)
			return
		}
		page, err := values.Pagination()
		if err != nil {
			h.invalid(w, r)
			return
		}
		ctx := r.Context()
		if workspaceID := values.String("workspaceId"); workspaceID != "" {
			principal, authErr := authz.RequireWorkspace(ctx, workspaceID)
			if authErr != nil {
				h.authFailure(w, r, authErr)
				return
			}
			ctx = llmgateway.WithWorkspaceModelScope(iam.WithPrincipal(ctx, principal), workspaceID)
		}
		items, err := h.config.LLMGateways.StatusCurrent(ctx, values.String("gatewayId"))
		if err != nil {
			h.gatewayFailure(w, r, err)
			return
		}
		response.List(w, r, http.StatusOK, pageSlice(items, page), len(items))
	case "platform-llm-credential/set", "embedding-credential/set":
		input, ok := h.platformCredentialInput(w, r, operation == "embedding-credential/set")
		if !ok {
			return
		}
		var value any
		var err error
		if operation == "embedding-credential/set" {
			value, err = h.config.LLMGateways.SetEmbeddingPlatform(r.Context(), input)
		} else {
			value, err = h.config.LLMGateways.SetPlatform(r.Context(), input)
		}
		h.writeGateway(w, r, value, err)
	case "platform-llm-credential/status", "embedding-credential/status":
		values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "gatewayId"}, {Name: "page"}, {Name: "size"}}})
		if err != nil {
			h.invalid(w, r)
			return
		}
		page, err := values.Pagination()
		if err != nil {
			h.invalid(w, r)
			return
		}
		var items []llmgateway.PlatformCredentialStatus
		if operation == "embedding-credential/status" {
			items, err = h.config.LLMGateways.StatusEmbeddingPlatform(r.Context(), values.String("gatewayId"))
		} else {
			items, err = h.config.LLMGateways.StatusPlatform(r.Context(), values.String("gatewayId"))
		}
		if err != nil {
			h.gatewayFailure(w, r, err)
			return
		}
		response.List(w, r, http.StatusOK, pageSlice(items, page), len(items))
	case "platform-llm-credential/delete", "embedding-credential/delete":
		var input llmgateway.DeletePlatformCredentialRequest
		if !h.json(w, r, &input) {
			return
		}
		var value any
		var err error
		if operation == "embedding-credential/delete" {
			value, err = h.config.LLMGateways.DeleteEmbeddingPlatform(r.Context(), input)
		} else {
			value, err = h.config.LLMGateways.DeletePlatform(r.Context(), input)
		}
		h.writeGateway(w, r, value, err)
	case "workspace-llmcredential/status":
		values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}, {Name: "gatewayId"}, {Name: "page"}, {Name: "size"}}})
		if err != nil {
			h.invalid(w, r)
			return
		}
		if _, err = authz.RequireWorkspaceAdmin(r.Context(), values.String("workspaceId")); err != nil {
			h.authFailure(w, r, err)
			return
		}
		page, err := values.Pagination()
		if err != nil {
			h.invalid(w, r)
			return
		}
		items, err := h.config.LLMGateways.StatusWorkspace(r.Context(), values.String("workspaceId"), values.String("gatewayId"))
		if err != nil {
			h.gatewayFailure(w, r, err)
			return
		}
		response.List(w, r, http.StatusOK, pageSlice(items, page), len(items))
	case "workspace-llmcredential/set":
		var input llmgateway.SetWorkspaceCredentialRequest
		if !h.json(w, r, &input) {
			return
		}
		if _, err := authz.RequireWorkspaceAdmin(r.Context(), input.WorkspaceID); err != nil {
			h.authFailure(w, r, err)
			return
		}
		value, err := h.config.LLMGateways.SetWorkspace(r.Context(), input)
		h.writeGateway(w, r, value, err)
	case "workspace-llmcredential/delete":
		var input llmgateway.DeleteWorkspaceCredentialRequest
		if !h.json(w, r, &input) {
			return
		}
		if _, err := authz.RequireWorkspaceAdmin(r.Context(), input.WorkspaceID); err != nil {
			h.authFailure(w, r, err)
			return
		}
		value, err := h.config.LLMGateways.DeleteWorkspace(r.Context(), input)
		h.writeGateway(w, r, value, err)
	case "llm-agent-model/get":
		value, err := h.config.LLMGateways.GetPlatformAgentModel(r.Context())
		h.writeGateway(w, r, value, err)
	case "llm-agent-model/select":
		var input llmgateway.SelectPlatformAgentModelRequest
		if !h.json(w, r, &input) {
			return
		}
		value, err := h.config.LLMGateways.SelectPlatformAgentModel(r.Context(), input)
		h.writeGateway(w, r, value, err)
	case "developer-agent-cliprofiles/list":
		values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "page"}, {Name: "size"}}})
		if err != nil {
			h.invalid(w, r)
			return
		}
		page, err := values.Pagination()
		if err != nil {
			h.invalid(w, r)
			return
		}
		items, err := h.config.LLMGateways.ListDeveloperAgentCLIProfiles(r.Context())
		if err != nil {
			h.gatewayFailure(w, r, err)
			return
		}
		response.List(w, r, http.StatusOK, pageSlice(items, page), len(items))
	case "developer-agent-cliprofiles/configure":
		var input llmgateway.ConfigureDeveloperAgentCLIProfileRequest
		if !h.json(w, r, &input) {
			return
		}
		value, err := h.config.LLMGateways.ConfigureDeveloperAgentCLIProfile(r.Context(), input)
		h.writeGateway(w, r, value, err)
	}
}
