package agentshttp

import (
	"net/http"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// serveOwn 处理自行解码请求的路由：待办箱的两个路由、试运行、触发方式读取、产物下载、模型列表、
// 定时预览、流程摘要和运行列表。其它路由返回 false，由 ServeHTTP 继续处理。
func (h Handler) serveOwn(w http.ResponseWriter, r *http.Request) bool {
	switch r.Method + " " + r.URL.Path {
	case "POST /api/v1/cowork/flow-memory-settings":
		h.flowMemorySettings(w, r)
	case "POST /api/v1/cowork/flow-memory-review":
		h.flowMemoryReview(w, r)
	case "GET /api/v1/cowork/concurrency-get", "POST /api/v1/cowork/concurrency-save":
		h.concurrency(w, r)
	case "GET /api/v1/cowork/run-tools":
		h.toolCalls(w, r)
	case "POST /api/v1/cowork/run-tool-content":
		h.toolContent(w, r)
	case "GET /api/v1/cowork/flow-summary-list":
		h.flowSummaryList(w, r)
	case "GET /api/v1/cowork/run-list":
		h.runList(w, r)
	case "GET /api/v1/cowork/run-get":
		h.runGet(w, r)
	case "GET /api/v1/cowork/wait-list":
		h.waitList(w, r)
	case "POST /api/v1/cowork/wait-resolve":
		h.waitResolve(w, r)
	case "POST /api/v1/cowork/run-trial":
		h.trial(w, r)
	case "GET /api/v1/cowork/flow-trigger-get":
		h.flowTrigger(w, r)
	case "GET /api/v1/cowork/artifact-download":
		h.artifactDownload(w, r)
	case "GET /api/v1/cowork/model-list":
		h.modelList(w, r)
	case "GET /api/v1/cowork/schedule-preview":
		h.schedulePreview(w, r)
	default:
		return false
	}
	return true
}

// waitRequest 是 wait-resolve 的请求体。Decision 是 approve 或 reject。
type waitRequest struct {
	WorkspaceID string `json:"workspaceId"`
	WaitID      string `json:"waitId"`
	Decision    string `json:"decision"`
}

// waitList 返回当前用户可以处理的 open 等待项。
func (h Handler) waitList(w http.ResponseWriter, r *http.Request) {
	workspace := r.URL.Query().Get("workspaceId")
	principal, err := authz.RequireWorkspace(r.Context(), workspace)
	if err != nil {
		failure(w, r, agentsservice.ErrForbidden)
		return
	}
	values, err := h.Service.ListWaits(r.Context(), principal, workspace)
	if err != nil {
		failure(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if len(values) == 0 {
		w.Header().Set("X-Fusion-Inbox-Retired", "1")
	}
	response.List(w, r, http.StatusOK, values, len(values))
}

// waitResolve 记录一个决定。它要求 Idempotency-Key；决定本身是幂等的，所以不保存键。
func (h Handler) waitResolve(w http.ResponseWriter, r *http.Request) {
	if key := r.Header.Get("Idempotency-Key"); key == "" || len(key) > 200 {
		failure(w, r, agentsservice.ErrInvalid)
		return
	}
	request, ok := decodeBody[waitRequest](w, r)
	if !ok {
		return
	}
	principal, err := authz.RequireWorkspace(r.Context(), request.WorkspaceID)
	if err != nil {
		failure(w, r, agentsservice.ErrForbidden)
		return
	}
	value, err := h.Service.ResolveWait(r.Context(), principal, request.WorkspaceID, request.WaitID, request.Decision)
	if err != nil {
		failure(w, r, err)
		return
	}
	response.OK(w, r, value)
}
