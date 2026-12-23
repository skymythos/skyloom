package agentflowshttp

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// Handler 处理 /api/v1/agent-flows/run-create 与 run-receipt 请求（鉴权交由统一 OpenAPI Key 双模中间件与工作区权限检验）。
type Handler struct {
	Queue *agentsservice.EventQueue
}

type runCommand struct {
	WorkspaceID  string         `json:"workspaceId"`
	DefinitionID string         `json:"definitionId"`
	Revision     uint64         `json:"revision,omitempty"`
	Inputs       map[string]any `json:"inputs,omitempty"`
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	operation := strings.TrimPrefix(r.URL.Path, "/api/v1/agent-flows/")
	switch {
	case operation == "run-receipt" && r.Method == http.MethodGet:
		h.runReceipt(w, r)
	case operation == "run-create" && r.Method == http.MethodPost:
		request, ok := decode[runCommand](w, r)
		if ok {
			h.runCreate(w, r, request)
		}
	default:
		http.NotFound(w, r)
	}
}

func (h Handler) runCreate(w http.ResponseWriter, r *http.Request, request runCommand) {
	caller, ok := h.caller(w, r, request.WorkspaceID, request.DefinitionID)
	if !ok {
		return
	}
	receipt, replayed, err := h.Queue.RequestFlowRun(r.Context(), caller, request.WorkspaceID, request.DefinitionID,
		request.Revision, request.Inputs, r.Header.Get("Idempotency-Key"))
	if err != nil {
		fail(w, r, err)
		return
	}
	if replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	response.Accepted(w, r, receipt)
}

func (h Handler) runReceipt(w http.ResponseWriter, r *http.Request) {
	workspace := r.URL.Query().Get("workspaceId")
	caller, ok := h.caller(w, r, workspace, "")
	if !ok {
		return
	}
	receipt, err := h.Queue.FlowRunReceipt(r.Context(), caller, workspace, r.URL.Query().Get("requestId"))
	if err != nil {
		fail(w, r, err)
		return
	}
	if mc, isMachine := openapikey.CallerFromContext(r.Context()); isMachine && receipt.DefinitionID != "" {
		if !mc.Allows(openapikey.ScopeAutomationRunsCreate, openapikey.ResourceAutomationFlow, receipt.DefinitionID) {
			fail(w, r, agentsservice.ErrForbidden)
			return
		}
	}
	response.OK(w, r, receipt)
}

func (h Handler) caller(w http.ResponseWriter, r *http.Request, workspace, definitionID string) (agentsservice.FlowCaller, bool) {
	if mc, isMachine := openapikey.CallerFromContext(r.Context()); isMachine {
		caller, allowed := machineFlowCaller(mc, workspace, definitionID)
		if !allowed {
			fail(w, r, agentsservice.ErrForbidden)
			return agentsservice.FlowCaller{}, false
		}
		return caller, true
	}
	principal, err := authz.RequireWorkspaceWriter(r.Context(), workspace)
	if err != nil {
		fail(w, r, agentsservice.ErrForbidden)
		return agentsservice.FlowCaller{}, false
	}
	return agentsservice.FlowCaller{Kind: "user", Owner: principal.SubjectID, Principal: principal}, true
}

func decode[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	var request T
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	var extra any
	if decoder.Decode(&request) != nil || decoder.Decode(&extra) != io.EOF {
		fail(w, r, agentsservice.ErrInvalid)
		return request, false
	}
	return request, true
}

func fail(w http.ResponseWriter, r *http.Request, err error) {
	fault := response.Fault{Status: 500, Code: "agent_flows.failed", Info: "Agent flow operation failed."}
	switch {
	case errors.Is(err, agentsservice.ErrInvalid):
		fault = response.Fault{Status: 400, Code: "agent_flows.invalid", Info: err.Error()}
	case errors.Is(err, agentsservice.ErrInvalidInputs):
		fault = response.Fault{Status: 400, Code: "agent_flows.invalid_inputs", Info: err.Error(), Data: err}
	case errors.Is(err, agentsservice.ErrForbidden):
		fault = response.Fault{Status: 403, Code: "agent_flows.forbidden", Info: "Agent flow access denied."}
	case errors.Is(err, agentsservice.ErrNotFound):
		fault = response.Fault{Status: 404, Code: "agent_flows.not_found", Info: "Agent flow resource not found."}
	case errors.Is(err, agentsservice.ErrConflict):
		fault = response.Fault{Status: 409, Code: "agent_flows.idempotency_conflict", Info: "Agent flow request conflicts with an existing idempotency key."}
	case errors.Is(err, agentsservice.ErrFlowPaused):
		fault = response.Fault{Status: 409, Code: "agent_flows.flow_paused", Info: "Agent flow is paused."}
	}
	response.Failure(w, r, fault)
}
