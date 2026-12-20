package taskruntime

import (
	"errors"
	"net/http"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h *Handler) getRoleAgentState(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "conversationId", Required: true})
	if !ok {
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok || !h.requireRoleAgents(w, r) {
		return
	}
	value, err := h.services.RoleAgents.List(r.Context(), principal, values.String("workspaceId"), values.String("conversationId"))
	if err != nil {
		roleAgentFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) recommendRoleAgent(w http.ResponseWriter, r *http.Request) {
	var request collaboration.RecommendRequest
	if !body(w, r, &request) {
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok || !h.requireRoleAgents(w, r) {
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	request.IdempotencyKey = key
	value, err := h.services.RoleAgents.RecommendByUser(r.Context(), principal, request)
	if err != nil {
		roleAgentFailure(w, r, err)
		return
	}
	response.Accepted(w, r, value)
}

func (h *Handler) dispatchRoleAgent(w http.ResponseWriter, r *http.Request) {
	var request collaboration.DirectDispatchRequest
	if !body(w, r, &request) {
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok || !h.requireRoleAgents(w, r) {
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	request.IdempotencyKey = key
	value, err := h.services.RoleAgents.DispatchDirect(r.Context(), principal, request)
	if err != nil {
		roleAgentFailure(w, r, err)
		return
	}
	response.Accepted(w, r, value)
}

func (h *Handler) decideRoleAgent(w http.ResponseWriter, r *http.Request) {
	var request collaboration.DecisionRequest
	if !body(w, r, &request) {
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok || !h.requireRoleAgents(w, r) {
		return
	}
	recommendation, session, err := h.services.RoleAgents.Decide(r.Context(), principal, request)
	if err != nil {
		roleAgentFailure(w, r, err)
		return
	}
	type roleAgentDecisionResponse struct {
		Recommendation collaboration.Recommendation `json:"recommendation"`
		Session        *collaboration.Session       `json:"session"`
	}
	response.OK(w, r, roleAgentDecisionResponse{Recommendation: recommendation, Session: session})
}

func (h *Handler) leaveRoleAgent(w http.ResponseWriter, r *http.Request) {
	var request collaboration.LeaveRequest
	if !body(w, r, &request) {
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok || !h.requireRoleAgents(w, r) {
		return
	}
	value, err := h.services.RoleAgents.Leave(r.Context(), principal, request)
	if err != nil {
		roleAgentFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) listRoleAgentCredentials(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "agentAssetId", Required: true})
	if !ok {
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok || !h.requireRoleAgents(w, r) {
		return
	}
	value, err := h.services.RoleAgents.ListCredentialStatuses(r.Context(), principal, values.String("workspaceId"), values.String("agentAssetId"))
	if err != nil {
		roleAgentFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) saveRoleAgentCredential(w http.ResponseWriter, r *http.Request) {
	var request collaboration.SaveCredentialRequest
	if !body(w, r, &request) {
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok || !h.requireRoleAgents(w, r) {
		return
	}
	value, err := h.services.RoleAgents.SaveCredential(r.Context(), principal, request)
	if err != nil {
		roleAgentFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) deleteRoleAgentCredential(w http.ResponseWriter, r *http.Request) {
	var request collaboration.DeleteCredentialRequest
	if !body(w, r, &request) {
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok || !h.requireRoleAgents(w, r) {
		return
	}
	if err := h.services.RoleAgents.DeleteCredential(r.Context(), principal, request); err != nil {
		roleAgentFailure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"deleted": true})
}

func (h *Handler) requireRoleAgents(w http.ResponseWriter, r *http.Request) bool {
	if h.services.RoleAgents == nil {
		unavailable(w, r, "role_agent.unavailable", "Role Agent collaboration is unavailable.")
		return false
	}
	return true
}

func roleAgentFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, workspaceagent.ErrModelProtocolChangeRequiresNewConversation):
		fail(w, r, http.StatusConflict, "role_agent.model_protocol_change_requires_new_conversation", "当前会话的模型协议已固定，请新建会话后切换此模型。")
	case errors.Is(err, workspaceagent.ErrModelRuntimeUnconfigured):
		fail(w, r, http.StatusUnprocessableEntity, "role_agent.model_runtime_unconfigured", "Select a model compatible with an execution CLI for this Agent.")
	case errors.Is(err, workspaceagent.ErrModelRuntimeUnavailable):
		fail(w, r, http.StatusUnprocessableEntity, "role_agent.model_runtime_unavailable", "The execution CLI is incompatible with the model protocols or required token capacities are missing. Check the model capabilities.")
	case errors.Is(err, collaboration.ErrPersonalCredentialRequired):
		chatFailure(w, r, workspaceagent.ErrPersonalCredentialUnavailable)
	case errors.Is(err, environmentconfig.ErrForbidden):
		fail(w, r, http.StatusForbidden, "environment_config.forbidden", "You cannot use this artifact environment configuration.")
	case errors.Is(err, environmentconfig.ErrMissingKeys):
		fail(w, r, http.StatusUnprocessableEntity, "environment_config.missing_keys", "The selected environment is missing required artifact variables.")
	case errors.Is(err, environmentconfig.ErrNotFound), errors.Is(err, environmentconfig.ErrInvalid):
		fail(w, r, http.StatusBadRequest, "environment_config.invalid", "Select an available environment and published artifact template.")
	case errors.Is(err, environmentconfig.ErrRevisionConflict):
		fail(w, r, http.StatusConflict, "environment_config.conflict", "The frozen environment configuration does not match this use.")

	case errors.Is(err, collaboration.ErrInvalid), errors.Is(err, collaborationrun.ErrInvalid):
		invalid(w, r)
	case errors.Is(err, collaboration.ErrForbidden), errors.Is(err, collaborationrun.ErrForbidden):
		fail(w, r, http.StatusForbidden, "role_agent.forbidden", "The Role Agent operation is forbidden.")
	case errors.Is(err, collaboration.ErrNotFound):
		fail(w, r, http.StatusNotFound, "role_agent.not_found", "The Role Agent resource was not found.")
	case errors.Is(err, collaboration.ErrConflict), errors.Is(err, collaborationrun.ErrConflict), errors.Is(err, collaborationrun.ErrRootNotActive), errors.Is(err, collaborationrun.ErrMembershipNotActive), errors.Is(err, collaborationrun.ErrTargetNotInRoot), errors.Is(err, collaborationrun.ErrIdempotencyConflict), errors.Is(err, collaborationrun.ErrAmbiguousWork):
		fail(w, r, http.StatusConflict, "role_agent.conflict", "The Role Agent state changed; refresh and retry.")
	case errors.Is(err, collaboration.ErrAgentUnavailable), errors.Is(err, collaboration.ErrUnsupportedBinding):
		fail(w, r, http.StatusConflict, "role_agent.release_unavailable", "The selected Agent Release cannot be used in this conversation.")
	case errors.Is(err, collaboration.ErrExecutionBindingRequired):
		fail(w, r, http.StatusConflict, "role_agent.execution_binding_required", "Configure a model for this Agent before dispatching it.")
	case errors.Is(err, collaboration.ErrPersonalCredentialRequired):
		chatFailure(w, r, workspaceagent.ErrPersonalCredentialUnavailable)
	case errors.Is(err, workspaceagent.ErrAgentServerUnavailable),
		errors.Is(err, workspaceagent.ErrSandboxWaking),
		errors.Is(err, workspaceagent.ErrSandboxRecoveryRequired),
		errors.Is(err, workspaceagent.ErrConversationNotReady),
		errors.Is(err, workspaceagent.ErrExecutionEnvironment):
		chatFailure(w, r, err)
	case errors.Is(err, collaboration.ErrMemoryUnavailable):
		unavailable(w, r, "role_agent.memory_unavailable", "Start the personal Development Environment to use this Role Agent's memory.")
	case errors.Is(err, collaboration.ErrExecutionUnavailable):
		unavailable(w, r, "role_agent.execution_unavailable", "The Role Agent execution is temporarily unavailable; retry with the same idempotency key.")
	default:
		fail(w, r, http.StatusInternalServerError, "role_agent.operation_failed", "The Role Agent operation failed.")
	}
}
