package platformconfighttp

import (
	"errors"
	"net/http"

	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type customConnectorWrite struct {
	ID               string   `json:"id"`
	WorkspaceID      string   `json:"workspaceId"`
	Name             string   `json:"name"`
	Description      string   `json:"description,omitempty"`
	EnvironmentName  string   `json:"environmentName,omitempty"`
	AuthorizationURL string   `json:"authorizationUrl,omitempty"`
	TokenURL         string   `json:"tokenUrl,omitempty"`
	ClientID         string   `json:"clientId,omitempty"`
	Scopes           []string `json:"scopes,omitempty"`
	Exposed          bool     `json:"exposed,omitempty"`
}

type saveCustomConnectorRequest struct {
	Connector        customConnectorWrite `json:"connector"`
	ClientSecret     *string              `json:"clientSecret,omitempty"`
	ExpectedRevision uint64               `json:"expectedRevision"`
}

func (h *Handler) customConnector(w http.ResponseWriter, r *http.Request, operation string) {
	if h.config.CustomConnectors == nil {
		h.unavailable(w, r, "custom_connector")
		return
	}
	switch operation {
	case "custom-connector/list", "platform-custom-connector/list":
		admin := operation == "platform-custom-connector/list"
		spec := decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}, {Name: "page"}, {Name: "size"}}}
		var values decode.Values
		var principalErr bool
		var principal = mustPrincipal(r)
		if admin {
			values, principal, principalErr = h.platformQueryValues(w, r, spec)
		} else {
			values, principal, principalErr = h.queryValues(w, r, spec)
		}
		if principalErr {
			return
		}
		if _, err := authz.RequireWorkspace(r.Context(), values.String("workspaceId")); err != nil {
			h.authFailure(w, r, err)
			return
		}
		page, err := values.Pagination()
		if err != nil {
			h.invalid(w, r)
			return
		}
		var items []customconnector.Connector
		if admin {
			items, err = h.config.CustomConnectors.ListAdmin(r.Context(), principal, values.String("workspaceId"))
		} else {
			items, err = h.config.CustomConnectors.List(r.Context(), principal, values.String("workspaceId"))
		}
		if err != nil {
			h.customFailure(w, r, err)
			return
		}
		response.List(w, r, http.StatusOK, pageSlice(items, page), len(items))
	case "platform-custom-connector/save":
		principal, ok := h.principal(w, r, true)
		if !ok {
			return
		}
		var input saveCustomConnectorRequest
		if !h.json(w, r, &input) {
			return
		}
		item, err := h.config.CustomConnectors.Save(r.Context(), principal, customconnector.SaveRequest{Connector: customconnector.Connector{ID: input.Connector.ID, WorkspaceID: input.Connector.WorkspaceID, Name: input.Connector.Name, Description: input.Connector.Description, EnvironmentName: input.Connector.EnvironmentName, AuthorizationURL: input.Connector.AuthorizationURL, TokenURL: input.Connector.TokenURL, ClientID: input.Connector.ClientID, Scopes: input.Connector.Scopes, Exposed: input.Connector.Exposed}, ClientSecret: input.ClientSecret, ExpectedRevision: input.ExpectedRevision})
		if err != nil {
			h.customFailure(w, r, err)
			return
		}
		if input.ExpectedRevision == 0 {
			response.Created(w, r, item)
		} else {
			response.OK(w, r, item)
		}
	case "platform-custom-connector/delete":
		principal, ok := h.principal(w, r, true)
		if !ok {
			return
		}
		var input customconnector.DeleteRequest
		if !h.json(w, r, &input) {
			return
		}
		if err := h.config.CustomConnectors.Delete(r.Context(), principal, input); err != nil {
			h.customFailure(w, r, err)
			return
		}
		response.OK(w, r, map[string]bool{"deleted": true})
	case "custom-connector/begin":
		principal, ok := h.principal(w, r, false)
		if !ok {
			return
		}
		var input customconnector.BeginRequest
		if !h.json(w, r, &input) {
			return
		}
		item, err := h.config.CustomConnectors.Begin(r.Context(), principal, input)
		if err != nil {
			h.customFailure(w, r, err)
			return
		}
		response.OK(w, r, item)
	case "custom-connector/status":
		values, principal, failed := h.queryValues(w, r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}, {Name: "page"}, {Name: "size"}}})
		if failed {
			return
		}
		page, err := values.Pagination()
		if err != nil {
			h.invalid(w, r)
			return
		}
		items, err := h.config.CustomConnectors.Status(r.Context(), principal, values.String("workspaceId"))
		if err != nil {
			h.customFailure(w, r, err)
			return
		}
		response.List(w, r, http.StatusOK, pageSlice(items, page), len(items))
	case "custom-connector/revoke":
		principal, ok := h.principal(w, r, false)
		if !ok {
			return
		}
		var input struct {
			WorkspaceID      string `json:"workspaceId"`
			ConnectorID      string `json:"connectorId"`
			ExpectedRevision uint64 `json:"expectedRevision"`
		}
		if !h.json(w, r, &input) {
			return
		}
		item, err := h.config.CustomConnectors.Revoke(r.Context(), principal, input.WorkspaceID, input.ConnectorID, input.ExpectedRevision)
		if err != nil {
			h.customFailure(w, r, err)
			return
		}
		response.OK(w, r, item)
	}
}

func (h *Handler) queryValues(w http.ResponseWriter, r *http.Request, spec decode.Spec) (decode.Values, interfacePrincipal, bool) {
	values, principal, ok := h.query(w, r, spec)
	return values, principal, !ok
}

func (h *Handler) platformQueryValues(w http.ResponseWriter, r *http.Request, spec decode.Spec) (decode.Values, interfacePrincipal, bool) {
	values, principal, ok := h.platformQuery(w, r, spec)
	return values, principal, !ok
}

type interfacePrincipal = iam.Principal

func mustPrincipal(r *http.Request) iam.Principal {
	principal, _ := authz.Principal(r.Context())
	return principal
}

func (h *Handler) customFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, customconnector.ErrForbidden):
		h.authFailure(w, r, authz.ErrForbidden)
	case errors.Is(err, customconnector.ErrNotFound):
		response.Failure(w, r, response.Fault{Status: http.StatusNotFound, Code: "custom_connector.not_found", Info: "Custom connector was not found."})
	case errors.Is(err, customconnector.ErrRevisionConflict):
		response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "custom_connector.revision_conflict", Info: "Custom connector changed; refresh and retry."})
	case errors.Is(err, customconnector.ErrInvalid):
		h.invalid(w, r)
	case errors.Is(err, customconnector.ErrAuthorization), errors.Is(err, customconnector.ErrSecretUnavailable):
		response.Failure(w, r, response.Fault{Status: http.StatusUnprocessableEntity, Code: "custom_connector.authorization_unavailable", Info: "Custom connector authorization is unavailable."})
	default:
		response.Failure(w, r, response.Fault{Status: http.StatusInternalServerError, Code: "custom_connector.operation_failed", Info: "Custom connector operation failed."})
	}
}
