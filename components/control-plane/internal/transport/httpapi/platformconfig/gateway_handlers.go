package platformconfighttp

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func (h *Handler) modelList(w http.ResponseWriter, r *http.Request) {
	workspaceID, purpose, principal, page, ok := h.parseModelListQuery(w, r)
	if !ok {
		return
	}
	gateways, err := h.config.LLMGateways.ListAvailable(r.Context())
	if err != nil {
		h.gatewayFailure(w, r, err)
		return
	}
	if purpose == "personal_task" {
		personal, personalErr := h.personalTaskModelDirectory(r, principal, workspaceID)
		if personalErr != nil {
			h.gatewayFailure(w, r, personalErr)
			return
		}
		gateways = append(gateways, personal...)
	}
	items := h.projectModelDirectory(r.Context(), principal, workspaceID, gateways)
	h.markWorkspaceDefaultModel(r, principal, workspaceID, items)
	response.List(w, r, http.StatusOK, pageSlice(items, page), len(items))
}

func (h *Handler) parseModelListQuery(w http.ResponseWriter, r *http.Request) (string, string, iam.Principal, decode.Page, bool) {
	values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId"}, {Name: "purpose"}, {Name: "page"}, {Name: "size"}}})
	if err != nil {
		h.invalid(w, r)
		return "", "", iam.Principal{}, decode.Page{}, false
	}
	workspaceID, purpose := values.String("workspaceId"), values.String("purpose")
	if purpose != "" && (purpose != "personal_task" || workspaceID == "") {
		h.invalid(w, r)
		return "", "", iam.Principal{}, decode.Page{}, false
	}
	var principal iam.Principal
	if workspaceID != "" {
		if principal, err = authz.RequireWorkspace(r.Context(), workspaceID); err != nil {
			h.authFailure(w, r, err)
			return "", "", iam.Principal{}, decode.Page{}, false
		}
	}
	page, err := values.Pagination()
	if err != nil {
		h.invalid(w, r)
		return "", "", iam.Principal{}, decode.Page{}, false
	}
	return workspaceID, purpose, principal, page, true
}

func (h *Handler) personalTaskModelDirectory(r *http.Request, principal iam.Principal, workspaceID string) ([]llmgateway.AvailableGateway, error) {
	if h.config.BrowserSession == nil || !sameOriginPersonalModelKeys(r) {
		return nil, llmgateway.ErrForbidden
	}
	browser, ok := h.config.BrowserSession(r.Context(), r)
	if !ok || browser.SubjectID != principal.SubjectID || browser.Status != iam.UserActive || browser.IsService() || !browser.CanWriteWorkspace(workspaceID) {
		return nil, llmgateway.ErrForbidden
	}
	return h.config.LLMGateways.ListPersonalProviderGateways(iam.WithPrincipal(r.Context(), browser), workspaceID)
}

func (h *Handler) projectModelDirectory(ctx context.Context, principal iam.Principal, workspaceID string, gateways []llmgateway.AvailableGateway) []gatewayModel {
	items := make([]gatewayModel, 0)
	for _, gateway := range gateways {
		names := make([]string, 0, len(gateway.Models))
		for name := range gateway.Models {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			m := gateway.Models[name]
			if h.config.Models != nil && workspaceID != "" && h.config.Models.AuthorizeTaskModel(ctx, principal, workspaceID, gateway.ID, name) != nil {
				continue
			}
			items = append(items, gatewayModel{GatewayID: gateway.ID, GatewayName: gateway.Name, LogicalName: name, ProviderID: m.ProviderID, ModelID: m.ModelID, IconBrand: m.IconBrand, Protocol: m.Protocol, SupportedProtocols: append([]runnerv1.ModelProtocol(nil), m.SupportedProtocols...), PreferredRuntimeID: m.PreferredRuntimeID, BaseURL: m.BaseURL, GatewayBaseURL: gateway.BaseURL, ContextWindowTokens: m.ContextWindowTokens, MaxOutputTokens: m.MaxOutputTokens, InputModalities: slices.Clone(m.InputModalities), Pricing: m.Pricing})
		}
	}
	return items
}

func (h *Handler) markWorkspaceDefaultModel(r *http.Request, principal iam.Principal, workspaceID string, items []gatewayModel) {
	if workspaceID == "" {
		return
	}
	ctx := llmgateway.WithWorkspaceModelScope(iam.WithPrincipal(r.Context(), principal), workspaceID)
	selection, err := h.config.LLMGateways.DefaultModelReference(ctx)
	if err != nil {
		// 默认值仅用于选择偏好；读取失败不改变已经完成鉴权的可用目录和凭据要求。
		return
	}
	for index := range items {
		items[index].IsDefault = items[index].GatewayID == selection.GatewayID && items[index].LogicalName == selection.Model
	}
}

func (h *Handler) gatewayGet(w http.ResponseWriter, r *http.Request, embedding bool) {
	values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "id"}, {Name: "page"}, {Name: "size"}}})
	if err != nil {
		h.invalid(w, r)
		return
	}
	if values.String("id") != "" {
		var item llmgateway.Gateway
		if embedding {
			item, err = h.config.LLMGateways.GetEmbeddingAdmin(r.Context(), values.String("id"))
		} else {
			item, err = h.config.LLMGateways.GetAdmin(r.Context(), values.String("id"))
		}
		if err != nil {
			h.gatewayFailure(w, r, err)
			return
		}
		response.OK(w, r, projectGateway(item))
		return
	}
	page, err := values.Pagination()
	if err != nil {
		h.invalid(w, r)
		return
	}
	var items []llmgateway.Gateway
	if embedding {
		items, err = h.config.LLMGateways.ListEmbeddingAdmin(r.Context())
	} else {
		items, err = h.config.LLMGateways.ListAdmin(r.Context())
	}
	if err != nil {
		h.gatewayFailure(w, r, err)
		return
	}
	projected := make([]gatewayProjection, 0, len(items))
	for _, item := range items {
		projected = append(projected, projectGateway(item))
	}
	response.List(w, r, http.StatusOK, pageSlice(projected, page), len(projected))
}

func (h *Handler) gatewaySave(w http.ResponseWriter, r *http.Request, embedding bool) {
	var input saveGatewayRequest
	if !h.json(w, r, &input) {
		return
	}
	if !embedding && input.Gateway.Source != "" {
		h.invalid(w, r)
		return
	}
	models, ok := collectGatewayModels(input.Gateway.Models, embedding)
	if !ok {
		h.invalid(w, r)
		return
	}
	request := llmgateway.SaveRequest{Gateway: llmgateway.Gateway{Enabled: input.Gateway.Enabled, ID: input.Gateway.ID, Source: input.Gateway.Source, Name: input.Gateway.Name, BaseURL: input.Gateway.BaseURL, CatalogType: input.Gateway.CatalogType, Protocols: input.Gateway.Protocols, Models: models}, ExpectedRevision: input.ExpectedRevision}
	var item llmgateway.Gateway
	var err error
	if embedding {
		item, err = h.config.LLMGateways.SaveEmbedding(r.Context(), request)
	} else {
		item, err = h.config.LLMGateways.SaveActivatedModels(r.Context(), request)
	}
	if err != nil {
		h.gatewayFailure(w, r, err)
		return
	}
	if input.ExpectedRevision == 0 {
		response.Created(w, r, projectGateway(item))
	} else {
		response.OK(w, r, projectGateway(item))
	}
}

func collectGatewayModels(entries []gatewayModel, embedding bool) (map[string]llmgateway.Model, bool) {
	models := make(map[string]llmgateway.Model, len(entries))
	for _, m := range entries {
		key := m.LogicalName
		if embedding {
			key = m.ModelID
		}
		if key == "" {
			return nil, false
		}
		if _, exists := models[key]; exists {
			return nil, false
		}
		models[key] = projectGatewayModelInput(m)
	}
	return models, true
}

func projectGatewayModelInput(value gatewayModel) llmgateway.Model {
	return llmgateway.Model{
		ProviderID:          value.ProviderID,
		ModelID:             value.ModelID,
		IconBrand:           value.IconBrand,
		Protocol:            value.Protocol,
		SupportedProtocols:  slices.Clone(value.SupportedProtocols),
		PreferredRuntimeID:  value.PreferredRuntimeID,
		BaseURL:             value.BaseURL,
		EmbeddingDimension:  value.EmbeddingDimension,
		ContextWindowTokens: value.ContextWindowTokens,
		MaxOutputTokens:     value.MaxOutputTokens,
		InputModalities:     slices.Clone(value.InputModalities),
		Pricing:             value.Pricing,
	}
}

func projectGateway(value llmgateway.Gateway) gatewayProjection {
	names := make([]string, 0, len(value.Models))
	for name := range value.Models {
		names = append(names, name)
	}
	sort.Strings(names)
	models := make([]gatewayModel, 0, len(names))
	for _, name := range names {
		m := value.Models[name]
		models = append(models, gatewayModel{LogicalName: name, ProviderID: m.ProviderID, ModelID: m.ModelID, IconBrand: m.IconBrand, Protocol: m.Protocol, SupportedProtocols: append([]runnerv1.ModelProtocol(nil), m.SupportedProtocols...), PreferredRuntimeID: m.PreferredRuntimeID, BaseURL: m.BaseURL, EmbeddingDimension: m.EmbeddingDimension, ContextWindowTokens: m.ContextWindowTokens, MaxOutputTokens: m.MaxOutputTokens, InputModalities: slices.Clone(m.InputModalities), Pricing: m.Pricing})
	}
	source := llmgateway.GatewaySource("")
	sourceGatewayID := ""
	if value.Kind == llmgateway.GatewayKindEmbedding {
		source = value.Source
		sourceGatewayID = value.SourceGatewayID
	}
	return gatewayProjection{Enabled: value.Enabled, ID: value.ID, Source: source, SourceGatewayID: sourceGatewayID, Name: value.Name, BaseURL: value.BaseURL, CatalogType: value.CatalogType, Protocols: value.Protocols, Models: models, Revision: value.Revision}
}

func (h *Handler) writeGateway(w http.ResponseWriter, r *http.Request, value any, err error) {
	if err != nil {
		h.gatewayFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

var gatewayFaults = []struct {
	target error
	fault  response.Fault
}{
	{llmgateway.ErrKeyManagementBinding, response.Fault{Status: http.StatusConflict, Code: "gateway.key_management_binding", Info: "Existing managed keys are bound to the configured gateway and management scope."}},
	{llmgateway.ErrKeyManagementAuthorization, response.Fault{Status: http.StatusUnprocessableEntity, Code: "gateway.key_management_unauthorized", Info: "The management API rejected the credential."}},
	{llmgateway.ErrNotFound, response.Fault{Status: http.StatusNotFound, Code: "gateway.not_found", Info: "Gateway was not found."}},
	{llmgateway.ErrRevisionConflict, response.Fault{Status: http.StatusConflict, Code: "gateway.revision_conflict", Info: "Gateway changed; refresh and retry."}},
	{llmgateway.ErrGatewayInUse, response.Fault{Status: http.StatusConflict, Code: "gateway.in_use", Info: "Gateway has models or active default references; remove its models and active default references before deleting."}},
	{llmgateway.ErrGatewayDisabled, response.Fault{Status: http.StatusUnprocessableEntity, Code: "gateway.disabled", Info: "Gateway is disabled."}},
	{llmgateway.ErrGatewayAlreadyConfigured, response.Fault{Status: http.StatusConflict, Code: "gateway.already_configured", Info: "Gateway is already configured."}},
	{llmgateway.ErrSecretUnavailable, response.Fault{Status: http.StatusUnprocessableEntity, Code: "gateway.credential_unavailable", Info: "Gateway credential is unavailable."}},
	{llmgateway.ErrDiscoveryUnauthorized, response.Fault{Status: http.StatusUnprocessableEntity, Code: "gateway.discovery_unauthorized", Info: "Gateway rejected the credential or denied access to the selected model."}},
	{llmgateway.ErrDiscoveryFailed, response.Fault{Status: http.StatusBadGateway, Code: "gateway.discovery_failed", Info: "Gateway model discovery failed."}},
	{llmgateway.ErrEmbeddingProbeFailed, response.Fault{Status: http.StatusBadGateway, Code: "embedding_gateway.probe_failed", Info: "Embedding output dimension verification failed."}},
}

func (h *Handler) gatewayFailure(w http.ResponseWriter, r *http.Request, err error) {
	var modelError *llmgateway.ModelActivationError
	switch {
	case errors.As(err, &modelError):
		response.Failure(w, r, response.Fault{Status: http.StatusUnprocessableEntity, Code: "gateway.invalid_models", Info: "Review the selected models before saving.", Data: gatewayModelIssuesData{Issues: modelError.Issues}})
	case errors.Is(err, llmgateway.ErrKeyManagementUnavailable):
		h.unavailable(w, r, "gateway.key_management")
	case errors.Is(err, llmgateway.ErrForbidden):
		h.authFailure(w, r, authz.ErrForbidden)
	case errors.Is(err, llmgateway.ErrInvalid):
		h.invalid(w, r)
	default:
		for _, entry := range gatewayFaults {
			if errors.Is(err, entry.target) {
				response.Failure(w, r, entry.fault)
				return
			}
		}
		response.Failure(w, r, response.Fault{Status: http.StatusInternalServerError, Code: "gateway.operation_failed", Info: "Gateway operation failed."})
	}
}
