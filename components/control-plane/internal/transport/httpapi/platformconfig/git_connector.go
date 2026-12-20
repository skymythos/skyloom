package platformconfighttp

import (
	"context"
	"errors"
	"net/http"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h *Handler) gitConnector(w http.ResponseWriter, r *http.Request, operation string) {
	if h.config.GitConnectors == nil {
		h.unavailable(w, r, "git_connector")
		return
	}
	platform := operation == "git-connector/list" || operation == "git-connector/save"
	if _, ok := h.principal(w, r, platform); !ok {
		return
	}
	switch operation {
	case "git-connector/list-available", "git-connector/list":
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
		if platform {
			items, err := h.config.GitConnectors.ListAdmin(r.Context())
			if err != nil {
				h.gitFailure(w, r, err)
				return
			}
			response.List(w, r, http.StatusOK, pageSlice(items, page), len(items))
		} else {
			items, err := h.config.GitConnectors.ListAvailable(r.Context())
			if err != nil {
				h.gitFailure(w, r, err)
				return
			}
			response.List(w, r, http.StatusOK, pageSlice(items, page), len(items))
		}
	case "git-connector/resolve-repository":
		values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "connectorId", Required: true}, {Name: "repositoryUrl", Required: true}}})
		if err != nil {
			h.invalid(w, r)
			return
		}
		resolver, ok := h.config.GitConnectors.(interface {
			ResolveRemoteRepository(context.Context, string, string) (gitconnector.RemoteRepository, error)
		})
		if !ok {
			h.unavailable(w, r, "git_connector")
			return
		}
		item, err := resolver.ResolveRemoteRepository(r.Context(), values.String("connectorId"), values.String("repositoryUrl"))
		h.writeGit(w, r, item, err, false)
	case "git-connector/list-repositories":
		values, page, ok := h.gitListQuery(w, r, []decode.Field{{Name: "connectorId", Required: true}})
		if !ok {
			return
		}
		items, err := h.config.GitConnectors.ListRemoteRepositories(r.Context(), values.String("connectorId"))
		if err != nil {
			h.gitFailure(w, r, err)
			return
		}
		response.List(w, r, http.StatusOK, pageSlice(items, page), len(items))
	case "git-connector/list-branches":
		values, page, ok := h.gitListQuery(w, r, []decode.Field{{Name: "connectorId", Required: true}, {Name: "repository", Required: true}})
		if !ok {
			return
		}
		items, err := h.config.GitConnectors.ListRemoteBranches(r.Context(), values.String("connectorId"), values.String("repository"))
		if err != nil {
			h.gitFailure(w, r, err)
			return
		}
		response.List(w, r, http.StatusOK, pageSlice(items, page), len(items))
	case "git-connector/get-issue":
		values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "connectorId", Required: true}, {Name: "uri", Required: true}}})
		if err != nil {
			h.invalid(w, r)
			return
		}
		item, err := h.config.GitConnectors.GetRemoteIssue(r.Context(), values.String("connectorId"), values.String("uri"))
		h.writeGit(w, r, item, err, false)
	case "git-connector/save":
		var input gitconnector.SaveRequest
		if !h.json(w, r, &input) {
			return
		}
		item, err := h.config.GitConnectors.Save(r.Context(), input)
		h.writeGit(w, r, item, err, input.ExpectedRevision == 0)
	case "user-git-credential/status":
		values, page, ok := h.gitListQuery(w, r, []decode.Field{{Name: "connectorId"}})
		if !ok {
			return
		}
		items, err := h.config.GitConnectors.StatusCurrent(r.Context(), values.String("connectorId"))
		if err != nil {
			h.gitFailure(w, r, err)
			return
		}
		response.List(w, r, http.StatusOK, pageSlice(items, page), len(items))
	case "user-git-credential/delete":
		var input gitconnector.DeleteCredentialRequest
		if !h.json(w, r, &input) {
			return
		}
		item, err := h.config.GitConnectors.DeleteCurrent(r.Context(), input)
		h.writeGit(w, r, item, err, false)
	}
}

func (h *Handler) gitListQuery(w http.ResponseWriter, r *http.Request, fields []decode.Field) (decode.Values, decode.Page, bool) {
	fields = append(fields, decode.Field{Name: "page"}, decode.Field{Name: "size"})
	values, err := decode.Query(r, decode.Spec{Fields: fields})
	if err != nil {
		h.invalid(w, r)
		return decode.Values{}, decode.Page{}, false
	}
	page, err := values.Pagination()
	if err != nil {
		h.invalid(w, r)
		return decode.Values{}, decode.Page{}, false
	}
	return values, page, true
}
func (h *Handler) writeGit(w http.ResponseWriter, r *http.Request, value any, err error, created bool) {
	if err != nil {
		h.gitFailure(w, r, err)
		return
	}
	if created {
		response.Created(w, r, value)
	} else {
		response.OK(w, r, value)
	}
}
func (h *Handler) gitFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, gitconnector.ErrOAuthAuthorization):
		response.Failure(w, r, response.Fault{Status: http.StatusUnauthorized, Code: "git_connector.oauth_authorization_invalid", Info: "Git authorization could not be completed. Start authorization again."})
	case errors.Is(err, gitconnector.ErrForbidden):
		h.authFailure(w, r, authz.ErrForbidden)
	case errors.Is(err, gitconnector.ErrNotFound):
		response.Failure(w, r, response.Fault{Status: http.StatusNotFound, Code: "git_connector.not_found", Info: "Git connector was not found."})
	case errors.Is(err, gitconnector.ErrRevisionConflict):
		response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "git_connector.revision_conflict", Info: "Git connector or credential changed; refresh and retry."})
	case errors.Is(err, gitconnector.ErrSecretUnavailable):
		response.Failure(w, r, response.Fault{Status: http.StatusUnprocessableEntity, Code: "git_connector.credential_unavailable", Info: "No usable Git credential is configured."})
	case errors.Is(err, gitconnector.ErrRemoteUnauthorized):
		response.Failure(w, r, response.Fault{Status: http.StatusUnauthorized, Code: "git_connector.remote_unauthorized", Info: "The remote service rejected the Git credential."})
	case errors.Is(err, gitconnector.ErrRemoteUnavailable):
		response.Failure(w, r, response.Fault{Status: http.StatusBadGateway, Code: "git_connector.remote_unavailable", Info: "The Git remote service is unavailable."})
	case errors.Is(err, gitconnector.ErrInvalid):
		h.invalid(w, r)
	default:
		response.Failure(w, r, response.Fault{Status: http.StatusInternalServerError, Code: "git_connector.operation_failed", Info: "Git connector operation failed."})
	}
}
