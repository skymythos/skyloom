package taskruntime

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// chatProjectDispatchService 只接受当前真人身份；模型工具没有批准入口。
type chatProjectDispatchService interface {
	DispatchProjectThread(context.Context, iam.Principal, workspaceagent.ProjectThreadDispatchRequest) (workspaceagent.ProjectThreadDispatchOperation, error)
	GetProjectThreadDispatch(context.Context, iam.Principal, string, string, string, string, uint64) (workspaceagent.ProjectThreadDispatchOperation, error)
	ListProjectThreadDispatches(context.Context, iam.Principal, string, string, string) ([]workspaceagent.ProjectThreadDispatchOperation, error)
	DecideProjectThreadDispatch(context.Context, iam.Principal, workspaceagent.ProjectThreadDispatchDecision) (workspaceagent.ProjectThreadDispatchOperation, error)
	CancelProjectThreadDispatch(context.Context, iam.Principal, workspaceagent.ProjectThreadDispatchDecision) (workspaceagent.ProjectThreadDispatchOperation, error)
}

func (h *Handler) listChatProjectDispatches(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "projectId", Required: true}, decode.Field{Name: "parentConversationId", Required: true})
	if !ok {
		return
	}
	principal, service, ok := h.projectDispatcher(w, r, values.String("workspaceId"))
	if !ok {
		return
	}
	items, err := service.ListProjectThreadDispatches(r.Context(), principal, values.String("workspaceId"), values.String("projectId"), values.String("parentConversationId"))
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	if items == nil {
		items = []workspaceagent.ProjectThreadDispatchOperation{}
	}
	response.List(w, r, http.StatusOK, items, len(items))
}

func (h *Handler) dispatchChatProjectThread(w http.ResponseWriter, r *http.Request) {
	var input workspaceagent.ProjectThreadDispatchRequest
	if !body(w, r, &input) {
		return
	}
	principal, service, ok := h.projectDispatcher(w, r, input.WorkspaceID)
	if !ok {
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	input.RequestID = key
	result, err := service.DispatchProjectThread(r.Context(), principal, input)
	if err != nil {
		projectDispatchFailure(w, r, result, err)
		return
	}
	response.OK(w, r, result)
}

func (h *Handler) getChatProjectDispatch(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "projectId", Required: true}, decode.Field{Name: "parentConversationId", Required: true}, decode.Field{Name: "workItemId", Required: true}, decode.Field{Name: "operationRevision", Required: true})
	if !ok {
		return
	}
	revision, err := strconv.ParseUint(values.String("operationRevision"), 10, 64)
	if err != nil || revision == 0 {
		invalid(w, r)
		return
	}
	principal, service, ok := h.projectDispatcher(w, r, values.String("workspaceId"))
	if !ok {
		return
	}
	result, err := service.GetProjectThreadDispatch(r.Context(), principal, values.String("workspaceId"), values.String("projectId"), values.String("parentConversationId"), values.String("workItemId"), revision)
	if err != nil {
		projectDispatchFailure(w, r, result, err)
		return
	}
	response.OK(w, r, result)
}

// 冲突携带受管服务已核验的最新版本，客户端必须重新审阅后再提交。
func projectDispatchFailure(w http.ResponseWriter, r *http.Request, current workspaceagent.ProjectThreadDispatchOperation, err error) {
	if (errors.Is(err, workspaceagent.ErrConflict) || errors.Is(err, workspaceagent.ErrIdempotencyConflict)) && current.ID != "" {
		code := "chat.conflict"
		if errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
			code = "chat.idempotency_conflict"
		}
		type conflictData struct {
			Current workspaceagent.ProjectThreadDispatchOperation `json:"current"`
		}
		response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: code, Info: "派发请求冲突，请核对最新状态。", Data: conflictData{Current: current}})
		return
	}
	chatFailure(w, r, err)
}

func (h *Handler) decideChatProjectDispatch(w http.ResponseWriter, r *http.Request) {
	h.mutateChatProjectDispatch(w, r, false)
}

func (h *Handler) cancelChatProjectDispatch(w http.ResponseWriter, r *http.Request) {
	h.mutateChatProjectDispatch(w, r, true)
}

func (h *Handler) mutateChatProjectDispatch(w http.ResponseWriter, r *http.Request, cancel bool) {
	var input workspaceagent.ProjectThreadDispatchDecision
	if !body(w, r, &input) {
		return
	}
	principal, service, ok := h.projectDispatcher(w, r, input.WorkspaceID)
	if !ok {
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	input.RequestID = key
	var result workspaceagent.ProjectThreadDispatchOperation
	var err error
	if cancel {
		result, err = service.CancelProjectThreadDispatch(r.Context(), principal, input)
	} else {
		result, err = service.DecideProjectThreadDispatch(r.Context(), principal, input)
	}
	if err != nil {
		projectDispatchFailure(w, r, result, err)
		return
	}
	response.OK(w, r, result)
}

func (h *Handler) projectDispatcher(w http.ResponseWriter, r *http.Request, workspaceID string) (iam.Principal, chatProjectDispatchService, bool) {
	principal, ok := workspace(w, r, workspaceID)
	if !ok || !h.requireChat(w, r) {
		return principal, nil, false
	}
	service, ok := h.services.Chat.(chatProjectDispatchService)
	if !ok {
		unavailable(w, r, "chat.projects_unavailable", "项目派发服务不可用。")
	}
	return principal, service, ok
}
