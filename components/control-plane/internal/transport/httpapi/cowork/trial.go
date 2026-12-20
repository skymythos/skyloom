package agentshttp

import (
	"net/http"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// trialScopeRequest 是 run-trial 可选的单步或子图作用域参数。
type trialScopeRequest struct {
	UpstreamValues  map[string]automation.Values `json:"upstreamValues,omitempty"`
	TargetNodeID    string                       `json:"targetNodeId"`
	IncludeUpstream bool                         `json:"includeUpstream,omitempty"`
	UpstreamOutputs map[string]string            `json:"upstreamOutputs,omitempty"`
}

// trialRequest 是 run-trial 的请求体。试运行使用当前草稿，所以没有 revision；
// 严格解码拒绝它。
type trialRequest struct {
	WorkspaceID  string             `json:"workspaceId"`
	DefinitionID string             `json:"definitionId"`
	Inputs       map[string]any     `json:"inputs"`
	Scope        *trialScopeRequest `json:"scope,omitempty"`
}

// trial 用当前草稿创建试运行 Run，并以 202 返回。它要求 Idempotency-Key。
func (h Handler) trial(w http.ResponseWriter, r *http.Request) {
	request, ok := decodeBody[trialRequest](w, r)
	if !ok {
		return
	}
	principal, err := authz.RequireWorkspace(r.Context(), request.WorkspaceID)
	if err != nil {
		failure(w, r, agentsservice.ErrForbidden)
		return
	}
	var scope *agentsservice.TrialScope
	if request.Scope != nil {
		scope = &agentsservice.TrialScope{
			TargetNodeID:    request.Scope.TargetNodeID,
			IncludeUpstream: request.Scope.IncludeUpstream,
			UpstreamOutputs: request.Scope.UpstreamOutputs,
			UpstreamValues:  request.Scope.UpstreamValues,
		}
	}
	value, err := h.Service.TrialScoped(r.Context(), principal, request.WorkspaceID, request.DefinitionID, request.Inputs, scope, r.Header.Get("Idempotency-Key"))
	if err != nil {
		failure(w, r, err)
		return
	}
	response.Accepted(w, r, value)
}
