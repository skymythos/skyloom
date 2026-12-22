package autopilothttp

import (
	"errors"
	"net/http"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

const routePrefix = "/api/v1/autopilot/"

// Handler serves /api/v1/autopilot/* management and OpenAPI session endpoints.
type Handler struct {
	Service *autopilot.Service
}

type saveAgentBody struct {
	WorkspaceID      string                 `json:"workspaceId"`
	ExpectedRevision uint64                 `json:"expectedRevision,omitempty"`
	Agent            autopilot.ManagedAgent `json:"agent"`
}

type publishAgentBody struct {
	WorkspaceID           string `json:"workspaceId"`
	ExpectedDraftRevision uint64 `json:"expectedDraftRevision,omitempty"`
	PreviewDigest         string `json:"previewDigest,omitempty"`
}

type bindIMBody struct {
	WorkspaceID string `json:"workspaceId"`
	autopilot.BindIMChannelInput
}

type setIMStateBody struct {
	WorkspaceID string `json:"workspaceId"`
	Enabled     bool   `json:"enabled"`
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.Service == nil {
		fail(w, r, autopilot.ErrUnavailable)
		return
	}
	trimmed := strings.Trim(strings.TrimPrefix(r.URL.Path, routePrefix), "/")
	if trimmed == "" {
		http.NotFound(w, r)
		return
	}
	parts := strings.Split(trimmed, "/")
	if parts[0] == "sessions" || (len(parts) == 3 && parts[0] == "agents" && parts[2] == "sessions") {
		h.serveSessionRoutes(w, r, parts)
		return
	}
	h.serveAgentRoutes(w, r, parts)
}

func (h Handler) serveAgentRoutes(w http.ResponseWriter, r *http.Request, parts []string) {
	if _, isMachine := openapikey.CallerFromContext(r.Context()); isMachine {
		response.Failure(w, r, response.Fault{Status: http.StatusForbidden, Code: "openapikey.endpoint_not_exposed", Info: "This endpoint does not accept OpenAPI keys."})
		return
	}
	if parts[0] == "published-agents" && len(parts) == 1 && r.Method == http.MethodGet {
		h.listPublishedAgents(w, r)
		return
	}
	if parts[0] != "agents" {
		http.NotFound(w, r)
		return
	}
	h.dispatchAgentPath(w, r, parts)
}

func (h Handler) dispatchAgentPath(w http.ResponseWriter, r *http.Request, parts []string) {
	switch len(parts) {
	case 1:
		h.serveAgentsCollection(w, r)
	case 2:
		h.serveAgentItem(w, r, parts[1])
	case 3:
		h.serveAgentAction(w, r, parts[1], parts[2])
	case 4:
		h.serveAgentSubresourceItem(w, r, parts[1], parts[2], parts[3])
	case 5:
		h.serveAgentSubresourceAction(w, r, parts[1], parts[2], parts[3], parts[4])
	default:
		http.NotFound(w, r)
	}
}

func (h Handler) serveAgentSubresourceItem(w http.ResponseWriter, r *http.Request, agentID, resource, itemID string) {
	if resource == "im-bindings" && r.Method == http.MethodDelete {
		h.unbindIMChannel(w, r, agentID, itemID)
		return
	}
	http.NotFound(w, r)
}

func (h Handler) serveAgentSubresourceAction(w http.ResponseWriter, r *http.Request, agentID, resource, itemID, action string) {
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	switch {
	case resource == "versions" && action == "availability":
		h.setReleaseAvailability(w, r, agentID, itemID)
	case resource == "im-bindings" && action == "state":
		h.setIMChannelState(w, r, agentID, itemID)
	default:
		http.NotFound(w, r)
	}
}

func (h Handler) serveAgentsCollection(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.listAgents(w, r)
	case http.MethodPost:
		h.saveAgent(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (h Handler) serveAgentItem(w http.ResponseWriter, r *http.Request, agentID string) {
	switch r.Method {
	case http.MethodGet:
		h.getAgent(w, r, agentID)
	case http.MethodDelete:
		h.deleteAgent(w, r, agentID)
	default:
		http.NotFound(w, r)
	}
}

func (h Handler) serveAgentAction(w http.ResponseWriter, r *http.Request, agentID, action string) {
	if agentID == "employee-import" {
		h.serveEmployeeImportAction(w, r, action)
		return
	}
	if r.Method == http.MethodGet && action == "usage" {
		h.listAgentUsage(w, r, agentID)
		return
	}
	if r.Method == http.MethodPost {
		h.serveAgentPostAction(w, r, agentID, action)
		return
	}
	http.NotFound(w, r)
}

func (h Handler) serveEmployeeImportAction(w http.ResponseWriter, r *http.Request, action string) {
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	switch action {
	case "preview":
		h.previewEmployeeImport(w, r)
	case "apply":
		h.applyEmployeeImport(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (h Handler) serveAgentPostAction(w http.ResponseWriter, r *http.Request, agentID, action string) {
	switch action {
	case "publish-preview":
		h.previewAgentRelease(w, r, agentID)
	case "publish":
		h.publishAgent(w, r, agentID)
	case "im-bindings":
		h.bindIMChannel(w, r, agentID)
	default:
		http.NotFound(w, r)
	}
}

func (h Handler) listAgents(w http.ResponseWriter, r *http.Request) {
	workspaceID := r.URL.Query().Get("workspaceId")
	principal, err := authz.RequireWorkspace(r.Context(), workspaceID)
	if err != nil {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	list, err := h.Service.ListAgents(r.Context(), principal, workspaceID)
	if err != nil {
		fail(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, list, len(list))
}

func (h Handler) getAgent(w http.ResponseWriter, r *http.Request, agentID string) {
	workspaceID := r.URL.Query().Get("workspaceId")
	principal, err := authz.RequireWorkspace(r.Context(), workspaceID)
	if err != nil {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	agent, err := h.Service.GetAgent(r.Context(), principal, workspaceID, agentID)
	if err != nil {
		fail(w, r, err)
		return
	}
	response.OK(w, r, agent)
}

func (h Handler) saveAgent(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeJSON[saveAgentBody](w, r)
	if !ok {
		return
	}
	if body.WorkspaceID == "" || (body.Agent.WorkspaceID != "" && body.Agent.WorkspaceID != body.WorkspaceID) {
		fail(w, r, autopilot.ErrInvalid)
		return
	}
	principal, err := authz.RequireWorkspaceWriter(r.Context(), body.WorkspaceID)
	if err != nil {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	agent := body.Agent
	agent.WorkspaceID = body.WorkspaceID
	saved, err := h.Service.SaveAgent(r.Context(), principal, agent, body.ExpectedRevision)
	if err != nil {
		fail(w, r, err)
		return
	}
	if body.ExpectedRevision == 0 {
		response.Created(w, r, saved)
		return
	}
	response.OK(w, r, saved)
}

func (h Handler) deleteAgent(w http.ResponseWriter, r *http.Request, agentID string) {
	workspaceID := r.URL.Query().Get("workspaceId")
	principal, err := authz.RequireWorkspaceWriter(r.Context(), workspaceID)
	if err != nil {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	if err := h.Service.DeleteAgent(r.Context(), principal, workspaceID, agentID); err != nil {
		fail(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"deleted": true})
}

func (h Handler) publishAgent(w http.ResponseWriter, r *http.Request, agentID string) {
	body, ok := decodeJSON[publishAgentBody](w, r)
	if !ok {
		return
	}
	principal, err := authz.RequireWorkspaceWriter(r.Context(), body.WorkspaceID)
	if err != nil {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	key := r.Header.Get("Idempotency-Key")
	var ver autopilot.ManagedAgentVersion
	if key == "" && body.ExpectedDraftRevision == 0 && body.PreviewDigest == "" {
		ver, err = h.Service.PublishAgent(r.Context(), principal, body.WorkspaceID, agentID)
	} else {
		ver, err = h.Service.PublishAgentRelease(r.Context(), principal, body.WorkspaceID, agentID, autopilot.PublishInput{
			ExpectedDraftRevision: body.ExpectedDraftRevision, PreviewDigest: body.PreviewDigest, IdempotencyKey: key,
		})
	}
	if err != nil {
		fail(w, r, err)
		return
	}
	response.OK(w, r, ver)
}

func (h Handler) bindIMChannel(w http.ResponseWriter, r *http.Request, agentID string) {
	body, ok := decodeJSON[bindIMBody](w, r)
	if !ok {
		return
	}
	principal, err := authz.RequireWorkspaceWriter(r.Context(), body.WorkspaceID)
	if err != nil {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	agent, err := h.Service.BindIMChannel(r.Context(), principal, body.WorkspaceID, agentID, body.BindIMChannelInput)
	if err != nil {
		fail(w, r, err)
		return
	}
	response.OK(w, r, agent)
}

func (h Handler) setIMChannelState(w http.ResponseWriter, r *http.Request, agentID, provider string) {
	body, ok := decodeJSON[setIMStateBody](w, r)
	if !ok {
		return
	}
	principal, err := authz.RequireWorkspaceWriter(r.Context(), body.WorkspaceID)
	if err != nil {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	agent, err := h.Service.SetIMChannelState(r.Context(), principal, body.WorkspaceID, agentID, provider, body.Enabled)
	if err != nil {
		fail(w, r, err)
		return
	}
	response.OK(w, r, agent)
}

func (h Handler) unbindIMChannel(w http.ResponseWriter, r *http.Request, agentID, provider string) {
	workspaceID := r.URL.Query().Get("workspaceId")
	principal, err := authz.RequireWorkspaceWriter(r.Context(), workspaceID)
	if err != nil {
		fail(w, r, autopilot.ErrForbidden)
		return
	}
	agent, err := h.Service.UnbindIMChannel(r.Context(), principal, workspaceID, agentID, provider)
	if err != nil {
		fail(w, r, err)
		return
	}
	response.OK(w, r, agent)
}

func decodeJSON[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	out, err := decode.JSONMaxBytes[T](w, r, decode.DefaultBodyLimit)
	if err != nil {
		fail(w, r, autopilot.ErrInvalid)
		return out, false
	}
	return out, true
}

var autopilotErrorRules = []response.ErrorRule{
	response.Rule(autopilot.ErrAgentInUse, http.StatusConflict, "autopilot.agent_in_use", "Remove active Managed Agent references before deleting."),
	response.Rule(autopilot.ErrEmployeeSourceChanged, http.StatusConflict, "employee_source_changed", "Employee configuration changed. Refresh the import preview."),
	response.Rule(autopilot.ErrReleaseChanged, http.StatusConflict, "autopilot.publish_preview_changed", "Managed Agent draft or effective configuration changed. Refresh the publication preview."),
	response.Rule(autopilot.ErrIdempotencyKey, http.StatusConflict, "autopilot.publish_key_conflict", "Publish key was already used for a different request."),
	response.Rule(autopilot.ErrReleaseUnavailable, http.StatusConflict, "autopilot.release_unavailable", "Managed Agent release is unavailable."),
	response.Rule(autopilot.ErrMCPAuthRequired, http.StatusPreconditionFailed, "autopilot.mcp_auth_required", "MCP personal credentials or authorization are required."),

	{Targets: []error{autopilot.ErrInvalid}, Fault: response.Fault{Status: http.StatusBadRequest, Code: "autopilot.invalid"}, DynamicInfo: error.Error},
	response.Rule(autopilot.ErrForbidden, http.StatusForbidden, "autopilot.forbidden", "Autopilot access denied."),
	{Targets: []error{autopilot.ErrNotFound, autopilot.ErrUnpublished}, Fault: response.Fault{Status: http.StatusNotFound, Code: "autopilot.not_found"}, DynamicInfo: error.Error},
	{Targets: []error{autopilot.ErrIMAppAlreadyBound}, Fault: response.Fault{Status: http.StatusConflict, Code: "autopilot.im_app_already_bound"}, DynamicInfo: error.Error},
	{Targets: []error{autopilot.ErrConflict}, Fault: response.Fault{Status: http.StatusConflict, Code: "autopilot.conflict"}, DynamicInfo: error.Error},
	response.Rule(autopilot.ErrCredentialInvalid, http.StatusBadRequest, "autopilot.im_credential_invalid", "IM bot credentials were rejected by the provider."),
	response.Rule(autopilot.ErrProviderUnavailable, http.StatusServiceUnavailable, "autopilot.im_provider_unavailable", "IM provider is temporarily unavailable."),
	{Targets: []error{autopilot.ErrUnavailable}, Fault: response.Fault{Status: http.StatusServiceUnavailable, Code: "autopilot.unavailable"}, DynamicInfo: error.Error},
}

type imAppConflictFaultData struct {
	HolderKind string `json:"holderKind"`
	HolderName string `json:"holderName,omitempty"`
	HolderID   string `json:"holderId,omitempty"`
}

func fail(w http.ResponseWriter, r *http.Request, err error) {
	if boundErr, ok := errors.AsType[*autopilot.IMAppAlreadyBoundError](err); ok {
		response.Failure(w, r, response.Fault{
			Status: http.StatusConflict,
			Code:   "autopilot.im_app_already_bound",
			Info:   boundErr.Error(),
			Data:   imAppConflictFaultData{HolderKind: boundErr.HolderKind, HolderName: boundErr.HolderName, HolderID: boundErr.HolderID},
		})
		return
	}
	defaultFault := response.Fault{Status: http.StatusInternalServerError, Code: "autopilot.failed", Info: "Autopilot operation failed."}
	response.WriteMappedError(w, r, err, defaultFault, autopilotErrorRules...)
}
