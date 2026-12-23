package platformconfighttp

import (
	"errors"
	"net/http"

	connectordefinition "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/definition"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	modelpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/policy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/userstate"
)

func (h *Handler) knowledgeConfig(w http.ResponseWriter, r *http.Request, operation string) {
	if h.config.Knowledge == nil {
		h.unavailable(w, r, "knowledge_configuration")
		return
	}
	principal, ok := h.principal(w, r, true)
	if !ok {
		return
	}
	p := knowledgePrincipal(principal)
	switch operation {
	case "platform-knowledge-model/list":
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
		items, err := h.config.Knowledge.ListPlatformModels(r.Context(), p)
		if err != nil {
			h.knowledgeConfigFailure(w, r, err)
			return
		}
		response.List(w, r, http.StatusOK, pageSlice(items, page), len(items))
	case "platform-knowledge-model/save":
		var input knowledge.SavePlatformModelRequest
		if !h.json(w, r, &input) {
			return
		}
		item, err := h.config.Knowledge.SavePlatformModel(r.Context(), p, input)
		h.writeKnowledgeConfig(w, r, item, err, input.ExpectedRevision == 0)
	case "knowledge-runtime/get":
		values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "organizationId", Required: true}}})
		if err != nil {
			h.invalid(w, r)
			return
		}
		item, err := h.config.Knowledge.GetOrganizationRuntime(r.Context(), p, values.String("organizationId"))
		h.writeKnowledgeConfig(w, r, item, err, false)
	case "knowledge-runtime/configure":
		var input knowledge.ConfigureOrganizationRuntimeRequest
		if !h.json(w, r, &input) {
			return
		}
		item, err := h.config.Knowledge.ConfigureOrganizationRuntime(r.Context(), p, input)
		h.writeKnowledgeConfig(w, r, item, err, input.ExpectedRevision == 0)
	}
}

func knowledgePrincipal(value iam.Principal) knowledge.Principal {
	p := knowledge.Principal{SubjectID: value.SubjectID, WorkspaceIDs: append([]string(nil), value.WorkspaceIDs...), WorkspaceOrganizations: map[string]string{}, SystemAdmin: value.IsPlatformAdmin(), PlatformOperator: value.CanOperatePlatform()}
	for _, m := range value.Memberships {
		if m.OrganizationID != "" && !contains(p.OrganizationIDs, m.OrganizationID) {
			p.OrganizationIDs = append(p.OrganizationIDs, m.OrganizationID)
		}
		p.WorkspaceOrganizations[m.WorkspaceID] = m.OrganizationID
		if !contains(p.WorkspaceIDs, m.WorkspaceID) {
			p.WorkspaceIDs = append(p.WorkspaceIDs, m.WorkspaceID)
		}
		if m.Role == iam.WorkspaceAdmin {
			p.WorkspaceAdminIDs = append(p.WorkspaceAdminIDs, m.WorkspaceID)
		}
		if m.Role == iam.WorkspaceViewer {
			p.WorkspaceViewerIDs = append(p.WorkspaceViewerIDs, m.WorkspaceID)
		}
	}
	if value.HasRole(iam.RoleWorkspaceAdmin) {
		p.WorkspaceAdminIDs = append(p.WorkspaceAdminIDs, value.WorkspaceIDs...)
	}
	return p
}
func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
func (h *Handler) writeKnowledgeConfig(w http.ResponseWriter, r *http.Request, value any, err error, created bool) {
	if err != nil {
		h.knowledgeConfigFailure(w, r, err)
		return
	}
	if created {
		response.Created(w, r, value)
	} else {
		response.OK(w, r, value)
	}
}
func (h *Handler) knowledgeConfigFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, knowledge.ErrForbidden):
		h.authFailure(w, r, authz.ErrForbidden)
	case errors.Is(err, knowledge.ErrNotFound):
		response.Failure(w, r, response.Fault{Status: http.StatusNotFound, Code: "knowledge_configuration.not_found", Info: "Knowledge configuration was not found."})
	case errors.Is(err, knowledge.ErrRevisionConflict):
		response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "knowledge_configuration.revision_conflict", Info: "Knowledge configuration changed; refresh and retry."})
	case errors.Is(err, knowledge.ErrConflict):
		response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "knowledge_configuration.conflict", Info: "Knowledge configuration conflicts with current state."})
	case errors.Is(err, knowledge.ErrBackendUnavailable):
		response.Failure(w, r, response.Fault{Status: http.StatusBadGateway, Code: "knowledge_configuration.backend_unavailable", Info: "Knowledge backend is unavailable."})
	case errors.Is(err, knowledge.ErrInvalid):
		h.invalid(w, r)
	default:
		response.Failure(w, r, response.Fault{Status: http.StatusInternalServerError, Code: "knowledge_configuration.operation_failed", Info: "Knowledge configuration operation failed."})
	}
}

func (h *Handler) experience(w http.ResponseWriter, r *http.Request, operation string) {
	if !h.hasWorkspaceGovernance(operation) {
		h.unavailable(w, r, "workspace_governance")
		return
	}

	principal, ok := h.principal(w, r, false)
	if !ok {
		return
	}
	switch operation {
	case "experience/resource-list":
		values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}, {Name: "kind"}, {Name: "page"}, {Name: "size"}}})
		if err != nil {
			h.invalid(w, r)
			return
		}
		if _, err = authz.RequireWorkspace(r.Context(), values.String("workspaceId")); err != nil {
			h.authFailure(w, r, err)
			return
		}
		page, err := values.Pagination()
		if err != nil {
			h.invalid(w, r)
			return
		}
		items, err := h.config.UserState.ListResourceStates(r.Context(), principal, values.String("workspaceId"), values.String("kind"))
		if err != nil {
			h.experienceFailure(w, r, err)
			return
		}
		response.List(w, r, http.StatusOK, pageSlice(items, page), len(items))
	case "experience/resource-save":
		var input userstate.SaveResourceStateRequest
		if !h.json(w, r, &input) {
			return
		}
		if _, err := authz.RequireWorkspace(r.Context(), input.WorkspaceID); err != nil {
			h.authFailure(w, r, err)
			return
		}
		item, err := h.config.UserState.SaveResourceState(r.Context(), principal, input)
		h.writeExperience(w, r, item, err, input.ExpectedRevision == 0)
	case "notification/list":
		values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}, {Name: "page"}, {Name: "size"}}})
		if err != nil {
			h.invalid(w, r)
			return
		}
		if _, err = authz.RequireWorkspace(r.Context(), values.String("workspaceId")); err != nil {
			h.authFailure(w, r, err)
			return
		}
		page, err := values.Pagination()
		if err != nil {
			h.invalid(w, r)
			return
		}
		items, err := h.config.UserState.ListNotifications(r.Context(), principal, values.String("workspaceId"))
		if err != nil {
			h.experienceFailure(w, r, err)
			return
		}
		response.List(w, r, http.StatusOK, pageSlice(items, page), len(items))
	case "notification/read":
		var input struct {
			WorkspaceID string   `json:"workspaceId"`
			IDs         []string `json:"ids"`
		}
		if !h.json(w, r, &input) {
			return
		}
		if _, err := authz.RequireWorkspace(r.Context(), input.WorkspaceID); err != nil {
			h.authFailure(w, r, err)
			return
		}
		if err := h.config.UserState.MarkNotificationsRead(r.Context(), principal, input.WorkspaceID, input.IDs); err != nil {
			h.experienceFailure(w, r, err)
			return
		}
		response.OK(w, r, map[string]bool{"updated": true})
	case "governance/model-policy-list":
		values, page, ok := h.governanceListQuery(w, r)
		if !ok {
			return
		}
		items, err := h.config.ModelPolicies.ListModelPolicies(r.Context(), principal, values.String("workspaceId"))
		if err != nil {
			h.experienceFailure(w, r, err)
			return
		}
		response.List(w, r, http.StatusOK, pageSlice(items, page), len(items))
	case "governance/model-policy-save":
		var input modelpolicy.SaveModelPolicyRequest
		if !h.json(w, r, &input) {
			return
		}
		if _, err := authz.RequireWorkspaceAdmin(r.Context(), input.WorkspaceID); err != nil {
			h.authFailure(w, r, err)
			return
		}
		item, err := h.config.ModelPolicies.SaveModelPolicy(r.Context(), principal, input)
		h.writeExperience(w, r, item, err, input.ExpectedRevision == 0)
	case "governance/connector-list":
		values, page, ok := h.governanceListQuery(w, r)
		if !ok {
			return
		}
		items, err := h.config.ConnectorDefinitions.ListConnectorDefinitions(r.Context(), principal, values.String("workspaceId"))
		if err != nil {
			h.experienceFailure(w, r, err)
			return
		}
		response.List(w, r, http.StatusOK, pageSlice(items, page), len(items))
	case "governance/connector-save":
		var input connectordefinition.SaveConnectorDefinitionRequest
		if !h.json(w, r, &input) {
			return
		}
		if _, err := authz.RequireWorkspaceAdmin(r.Context(), input.Connector.WorkspaceID); err != nil {
			h.authFailure(w, r, err)
			return
		}
		item, err := h.config.ConnectorDefinitions.SaveConnectorDefinition(r.Context(), principal, input)
		h.writeExperience(w, r, item, err, input.ExpectedRevision == 0)
	case "governance/connector-delete":
		var input struct {
			WorkspaceID      string `json:"workspaceId"`
			ConnectorID      string `json:"connectorId"`
			ExpectedRevision uint64 `json:"expectedRevision"`
		}
		if !h.json(w, r, &input) {
			return
		}
		if _, err := authz.RequireWorkspaceAdmin(r.Context(), input.WorkspaceID); err != nil {
			h.authFailure(w, r, err)
			return
		}
		if err := h.config.ConnectorDefinitions.DeleteConnectorDefinition(r.Context(), principal, input.WorkspaceID, input.ConnectorID, input.ExpectedRevision); err != nil {
			h.experienceFailure(w, r, err)
			return
		}
		response.OK(w, r, map[string]bool{"deleted": true})
	}
}
func (h *Handler) governanceListQuery(w http.ResponseWriter, r *http.Request) (decode.Values, decode.Page, bool) {
	values, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}, {Name: "page"}, {Name: "size"}}})
	if err != nil {
		h.invalid(w, r)
		return decode.Values{}, decode.Page{}, false
	}
	if _, err = authz.RequireWorkspace(r.Context(), values.String("workspaceId")); err != nil {
		h.authFailure(w, r, err)
		return decode.Values{}, decode.Page{}, false
	}
	page, err := values.Pagination()
	if err != nil {
		h.invalid(w, r)
		return decode.Values{}, decode.Page{}, false
	}
	return values, page, true
}
func (h *Handler) writeExperience(w http.ResponseWriter, r *http.Request, value any, err error, created bool) {
	if err != nil {
		h.experienceFailure(w, r, err)
		return
	}
	if created {
		response.Created(w, r, value)
	} else {
		response.OK(w, r, value)
	}
}
func (h *Handler) experienceFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, userstate.ErrForbidden), errors.Is(err, modelpolicy.ErrForbidden), errors.Is(err, connectordefinition.ErrForbidden):
		h.authFailure(w, r, authz.ErrForbidden)
	case errors.Is(err, userstate.ErrNotFound), errors.Is(err, modelpolicy.ErrNotFound), errors.Is(err, connectordefinition.ErrNotFound):
		response.Failure(w, r, response.Fault{Status: http.StatusNotFound, Code: "workspace_governance.not_found", Info: "Workspace governance resource was not found."})
	case errors.Is(err, userstate.ErrConflict), errors.Is(err, modelpolicy.ErrConflict), errors.Is(err, connectordefinition.ErrConflict):
		response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "workspace_governance.revision_conflict", Info: "Workspace governance state changed; refresh and retry."})
	case errors.Is(err, userstate.ErrInvalid), errors.Is(err, modelpolicy.ErrInvalid), errors.Is(err, connectordefinition.ErrInvalid):
		h.invalid(w, r)
	default:
		response.Failure(w, r, response.Fault{Status: http.StatusInternalServerError, Code: "workspace_governance.operation_failed", Info: "Workspace governance operation failed."})
	}
}

// hasWorkspaceGovernance 仅检查当前操作的领域服务；缺少通知服务不阻断模型或连接器治理。
func (h *Handler) hasWorkspaceGovernance(operation string) bool {
	switch operation {
	case "experience/resource-list", "experience/resource-save", "notification/list", "notification/read":
		return h.config.UserState != nil
	case "governance/model-policy-list", "governance/model-policy-save":
		return h.config.ModelPolicies != nil
	case "governance/connector-list", "governance/connector-save", "governance/connector-delete":
		return h.config.ConnectorDefinitions != nil
	default:
		return false
	}
}
