package taskruntime

import (
	"context"
	"errors"
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

type chatAgentPermissionResponder interface {
	RespondAgentSessionPermission(context.Context, iam.Principal, agentbotv1.PermissionResponse) error
}

func (h *Handler) respondAgentSessionPermission(w http.ResponseWriter, r *http.Request) {
	var input struct {
		WorkspaceID    string `json:"workspaceId"`
		ConversationID string `json:"conversationId"`
		TurnID         string `json:"turnId"`
		RequestID      string `json:"requestId"`
		OptionID       string `json:"optionId"`
	}
	if err := decode.JSONBody(r, &input, 8<<10); err != nil {
		invalid(w, r)
		return
	}
	principal, ok := workspace(w, r, input.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	responder, ok := h.services.Chat.(chatAgentPermissionResponder)
	if !ok {
		invalid(w, r)
		return
	}
	if err := responder.RespondAgentSessionPermission(r.Context(), principal, agentbotv1.PermissionResponse{
		WorkspaceID: input.WorkspaceID, ConversationID: input.ConversationID, TurnID: input.TurnID, RequestID: input.RequestID, OptionID: input.OptionID,
	}); err != nil {
		switch {
		case errors.Is(err, workspaceagent.ErrInvalid), errors.Is(err, conversationworkspace.ErrInvalid):
			invalid(w, r)
		case errors.Is(err, workspaceagent.ErrConflict), errors.Is(err, conversationworkspace.ErrConflict):
			fail(w, r, http.StatusConflict, "chat.session_permission_stale", "该审批请求已结束，请刷新执行记录。")
		case errors.Is(err, workspaceagent.ErrForbidden), errors.Is(err, workspaceagent.ErrWorkspaceMismatch), errors.Is(err, conversationworkspace.ErrForbidden):
			fail(w, r, http.StatusForbidden, "chat.session_permission_forbidden", "无权处理该会话的审批请求。")
		case errors.Is(err, workspaceagent.ErrNotFound):
			fail(w, r, http.StatusNotFound, "chat.session_not_found", "会话不存在或不可访问。")
		default:
			unavailable(w, r, "chat.session_permission_unavailable", "开发机暂时无法处理审批，请重试。")
		}
		return
	}
	response.OK(w, r, struct{}{})
}
