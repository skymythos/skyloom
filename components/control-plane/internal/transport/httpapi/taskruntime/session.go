package taskruntime

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type sessionMessageRequest struct {
	WorkspaceID string                 `json:"workspaceId"`
	TaskID      string                 `json:"taskId"`
	WorkNodeID  string                 `json:"workNodeId"`
	Message     string                 `json:"message"`
	ModelRef    *taskcontract.ModelRef `json:"modelRef,omitempty"`
	SessionID   string                 `json:"sessionId,omitempty"`
}

func (h *Handler) sendSessionMessage(w http.ResponseWriter, r *http.Request) {
	h.sessionMessage(w, r, false)
}

func (h *Handler) interveneSession(w http.ResponseWriter, r *http.Request) {
	h.sessionMessage(w, r, true)
}

func (h *Handler) sessionMessage(w http.ResponseWriter, r *http.Request, force bool) {
	var request sessionMessageRequest
	if !body(w, r, &request) {
		return
	}
	if strings.TrimSpace(request.WorkspaceID) == "" || strings.TrimSpace(request.TaskID) == "" || strings.TrimSpace(request.WorkNodeID) == "" || request.Message == "" || len(request.Message) > 4000 {
		invalid(w, r)
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok {
		return
	}
	if h.services.Tasks.Tasks == nil {
		unavailable(w, r, "session.unavailable", "Task Session messaging is unavailable.")
		return
	}
	if !force {
		// 终态续聊等待本轮完成再返回，期限覆盖 Runner 的 30 分钟 turn 上限。
		if deadlineErr := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(31 * time.Minute)); deadlineErr != nil && !errors.Is(deadlineErr, http.ErrNotSupported) {
			unavailable(w, r, "session.deadline_unavailable", "无法准备会话连接，请稍后重试。")
			return
		}
	}
	var err error
	if request.ModelRef != nil {
		if h.services.Tasks.SessionModels == nil {
			unavailable(w, r, "session.model_unavailable", "当前运行环境尚不支持切换模型。")
			return
		}
		err = h.services.Tasks.SessionModels.SendSessionMessageWithModel(r.Context(), request.WorkspaceID, request.TaskID, request.WorkNodeID, principal.SubjectID, request.SessionID, request.Message, *request.ModelRef, force)
	} else if force {
		err = h.services.Tasks.Tasks.Intervene(r.Context(), request.WorkspaceID, request.TaskID, request.WorkNodeID, request.Message)
	} else {

		err = h.services.Tasks.Tasks.QueueMessage(context.WithoutCancel(r.Context()), request.WorkspaceID, request.TaskID, request.WorkNodeID, request.Message)
	}
	switch {
	case errors.Is(err, taskcontract.ErrSessionContinuationUnavailable):
		fail(w, r, http.StatusConflict, "session.continuation_unavailable", "原会话或工作目录已不可用，或当前 CLI 不支持恢复原会话。消息未发送，历史结果保留。")
	case errors.Is(err, taskcontract.ErrSessionContinuationBusy):
		fail(w, r, http.StatusConflict, "session.continuation_busy", "当前会话正在处理消息或恢复执行，请稍后重试。")
	case errors.Is(err, taskpolicy.ErrUnavailable):
		unavailable(w, r, "session.authorization_unavailable", "暂时无法核对会话权限，请稍后重试。")
	case errors.Is(err, taskcontract.ErrTaskNotFound):
		fail(w, r, http.StatusNotFound, "task.not_found", "The Task was not found.")
	case errors.Is(err, taskcontract.ErrStageNotRunning):
		fail(w, r, http.StatusConflict, "worknode.not_running", "The WorkNode is not running.")
	case errors.Is(err, taskcontract.ErrSessionChanged):
		fail(w, r, http.StatusConflict, "session.changed", "当前 Session 已变化，请刷新后重新选择模型并发送。")
	case errors.Is(err, taskcontract.ErrSessionModelUnavailable):
		message := "当前 CLI 未提供所选模型的切换能力，请选择兼容模型。"
		if err != taskcontract.ErrSessionModelUnavailable {
			message = err.Error()
		}
		fail(w, r, http.StatusConflict, "session.model_unavailable", message)
	case errors.Is(err, taskpolicy.ErrForbidden), errors.Is(err, taskpolicy.ErrOrganizationInactive), errors.Is(err, taskpolicy.ErrDisabled), errors.Is(err, taskpolicy.ErrTokenExhausted), errors.Is(err, taskpolicy.ErrCostExhausted):
		fail(w, r, http.StatusForbidden, "session.model_forbidden", "当前用户或模型未获授权，或 Workspace 模型额度已用尽。")
	case err != nil:
		fail(w, r, http.StatusInternalServerError, "session.send_failed", "The Session message could not be sent.")
	default:
		response.Accepted(w, r, map[string]bool{"accepted": true})
	}
}
