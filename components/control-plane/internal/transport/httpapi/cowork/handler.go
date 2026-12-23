package agentshttp

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notificationconnection"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type Handler struct {
	Service *agentsservice.Service
	// Now 返回当前时间；为空时使用 time.Now。只有 schedule-preview 使用它。
	Now func() time.Time
}
type command struct {
	RestoreDraftRevision   uint64                            `json:"restoreDraftRevision,omitempty"`
	ConversionSourceDigest string                            `json:"conversionSourceDigest,omitempty"`
	RestoreRevision        uint64                            `json:"restoreRevision,omitempty"`
	ManagedAgentRef        *automation.ManagedAgentReference `json:"managedAgentRef,omitempty"`
	DraftOnly              bool                              `json:"draftOnly,omitempty"`
	NodeID                 string                            `json:"nodeId,omitempty"`
	AgentRef               *automation.AgentReference        `json:"agentRef,omitempty"`
	ExpectedGeneration     uint64                            `json:"expectedGeneration,omitempty"`
	WorkspaceID            string                            `json:"workspaceId"`
	DefinitionID           string                            `json:"definitionId,omitempty"`
	Definition             *definitionInput                  `json:"definition,omitempty"`
	ExpectedRevision       uint64                            `json:"expectedRevision,omitempty"`
	Revision               uint64                            `json:"revision,omitempty"`
	Inputs                 map[string]any                    `json:"inputs,omitempty"`
	RunID                  string                            `json:"runId,omitempty"`
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.serveOwn(w, r) {
		return
	}
	if _, isMachine := openapikey.CallerFromContext(r.Context()); isMachine {
		response.Failure(w, r, response.Fault{Status: http.StatusForbidden, Code: "openapikey.endpoint_not_exposed", Info: "This endpoint does not accept OpenAPI keys."})
		return
	}
	workspace := r.URL.Query().Get("workspaceId")
	var request command
	if r.Method == "POST" {
		var ok bool
		if request, ok = decodeBody[command](w, r); !ok {
			return
		}
		workspace = request.WorkspaceID
	}
	principal, err := authz.RequireWorkspace(r.Context(), workspace)
	if err != nil {
		failure(w, r, agentsservice.ErrForbidden)
		return
	}
	operation := strings.TrimPrefix(r.URL.Path, "/api/v1/cowork/")
	if r.Method == "GET" {
		switch operation {
		case "dashboard":
			value, err := h.Service.Dashboard(r.Context(), principal, workspace, dashboardPeriod(r))
			if err != nil {
				failure(w, r, err)
				return
			}
			response.OK(w, r, value)
			return
		case "definition-list":
			values, err := h.Service.ListFlows(r.Context(), principal, workspace)
			if err != nil {
				failure(w, r, err)
				return
			}
			response.List(w, r, 200, values, len(values))
			return
		case "definition-get":
			value, err := h.getDefinition(r, principal, workspace)
			if err != nil {
				failure(w, r, err)
				return
			}
			response.OK(w, r, value)
			return
		case "flow-memory-list":
			q := r.URL.Query()
			value, err := h.Service.ListFlowMemory(r.Context(), principal, workspace, q.Get("definitionId"), q.Get("cursor"))
			if err != nil {
				failure(w, r, err)
				return
			}
			response.OK(w, r, value)
			return
		case "revision-get":
			version, err := strconv.ParseUint(r.URL.Query().Get("revision"), 10, 64)
			if err != nil {
				failure(w, r, agentsservice.ErrInvalid)
				return
			}
			value, err := h.Service.Store.GetRevision(r.Context(), workspace, r.URL.Query().Get("definitionId"), version)
			if err != nil {
				failure(w, r, err)
				return
			}
			response.OK(w, r, value.AuthorView())
			return
		case "recovery-get":
			value, err := h.Service.RecoveryStatus(r.Context(), principal, workspace, r.URL.Query().Get("runId"), r.URL.Query().Get("commandId"))
			if err != nil {
				failure(w, r, err)
				return
			}
			response.OK(w, r, value)
			return
		}
	} else if r.Method == "POST" {
		switch operation {
		case "node-assign":
			value, err := h.assignNode(r, principal, workspace, request)
			if err != nil {
				failure(w, r, err)
				return
			}
			response.OK(w, r, value)
			return
		case "definition-check":
			if request.Definition == nil || request.Definition.WorkspaceID != workspace {
				failure(w, r, agentsservice.ErrInvalid)
				return
			}
			value, err := h.Service.Check(r.Context(), principal, request.Definition.Definition)
			if err != nil {
				failure(w, r, err)
				return
			}
			response.OK(w, r, value.AuthorView())
			return
		case "definition-save":
			if request.Definition == nil || request.Definition.WorkspaceID != workspace {
				failure(w, r, agentsservice.ErrInvalid)
				return
			}
			value, err := h.saveDefinition(r, principal, request)
			if err != nil {
				failure(w, r, err)
				return
			}
			response.OK(w, r, value)
			return
		case "definition-publish":
			value, err := h.publishDefinition(r, principal, workspace, request)
			if err != nil {
				failure(w, r, err)
				return
			}
			response.OK(w, r, value)
			return
		case "definition-pause", "definition-resume", "definition-delete":
			h.lifecycle(w, r, principal, operation, request)
			return
		case "run-create":
			value, err := h.Service.Invoke(r.Context(), principal, workspace, request.DefinitionID, request.Revision, request.Inputs, r.Header.Get("Idempotency-Key"))
			if err != nil {
				failure(w, r, err)
				return
			}
			response.Accepted(w, r, value)
			return
		case "run-recover":
			value, err := h.Service.Recover(r.Context(), principal, workspace, request.RunID, r.Header.Get("Idempotency-Key"), request.ExpectedGeneration)
			if err != nil {
				failure(w, r, err)
				return
			}
			response.Accepted(w, r, value)
			return
		case "run-cancel":
			if err := h.Service.Cancel(r.Context(), principal, workspace, request.RunID); err != nil {
				failure(w, r, err)
				return
			}
			response.OK(w, r, map[string]bool{"accepted": true})
			return
		}
	}
	http.NotFound(w, r)
}

// dashboardPeriod 读取看板的统计周期，默认 7d。
func dashboardPeriod(r *http.Request) string {
	if period := r.URL.Query().Get("period"); period != "" {
		return period
	}
	return "7d"
}

// decodeBody 严格解码 POST 请求体：未知字段和多余的 JSON 值都返回 400。
func decodeBody[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	var request T
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
	decoder.DisallowUnknownFields()
	var extra any
	if err := decoder.Decode(&request); err != nil {
		if _, ok := errors.AsType[*agentsservice.ManagedAgentError](err); ok {
			failure(w, r, err)
		} else {
			failure(w, r, agentsservice.ErrInvalid)
		}
		return request, false
	}
	if decoder.Decode(&extra) != io.EOF {
		failure(w, r, agentsservice.ErrInvalid)
		return request, false
	}
	return request, true
}
func failure(w http.ResponseWriter, r *http.Request, err error) {
	if refusal, ok := errors.AsType[*agentsservice.ManagedAgentError](err); ok {
		status, _, _ := coworkFault(err)
		response.Failure(w, r, response.Fault{Status: status, Code: refusal.Code, Info: refusal.Error(), Data: refusal})
		return
	}
	// 能力的拒绝码直接作为错误码，data 带上步骤和引用，Console 据此指出要修改的步骤。
	if refusal, ok := errors.AsType[*agentsservice.AdmissionError](err); ok && strings.HasPrefix(refusal.Code, "capability.") {
		response.Failure(w, r, response.Fault{Status: 400, Code: refusal.Code, Info: refusal.Error(), Data: refusal})
		return
	}
	status, code, info := coworkFault(err)
	response.Failure(w, r, response.Fault{Status: status, Code: code, Info: info})
}

// admissionFault 映射 run-create 准入失败原因。没有匹配时 ok 为 false。
func admissionFault(err error) (status int, code, info string, ok bool) {
	switch {
	case errors.Is(err, notificationconnection.ErrAuthorization):
		return 422, "cowork.notification_authorization_required", "请先由运行执行者在当前 Workspace 的“连接与授权”完成通知应用授权。", true
	case errors.Is(err, agentsservice.ErrRevisionUnpublished):
		return 404, "cowork.revision_not_published", "修订尚未发布，请先发布后再运行。", true
	case errors.Is(err, agentsservice.ErrModelCredential):
		return 422, "cowork.workspace_credential_required", "SkyMythos 缺少可用的 平台 Key，请联系管理员在平台 LLM 网关设置中配置后重试。", true
	case errors.Is(err, agentsservice.ErrIdempotencyRejected):
		return 409, "cowork.idempotency_rejected", err.Error(), true
	default:
		return 0, "", "", false
	}
}

// coworkFault 把 Cowork 错误映射为 HTTP 状态、错误码和可读原因。
func coworkFault(err error) (int, string, string) {
	if status, code, info, ok := admissionFault(err); ok {
		return status, code, info
	}
	switch {
	case errors.Is(err, agentsservice.ErrInvalid):
		return 400, "cowork.invalid", err.Error()
	case errors.Is(err, agentsservice.ErrForbidden):
		return 403, "cowork.forbidden", "Cowork access denied."
	case errors.Is(err, agentsservice.ErrNotFound):
		return 404, "cowork.not_found", "Cowork resource not found."
	case errors.Is(err, agentsservice.ErrConflict):
		return 409, "cowork.conflict", "Cowork revision or idempotency conflict. Reload before retrying."
	case errors.Is(err, agentsservice.ErrFlowMemoryUnavailable):
		return 503, "cowork.flow_memory_unavailable", "Flow memory service is temporarily unavailable."
	case errors.Is(err, agentsservice.ErrUnavailable):
		return 503, "cowork.unavailable", "Automation execution service is temporarily unavailable."
	default:
		return 500, "cowork.failed", "Cowork operation failed."
	}
}
