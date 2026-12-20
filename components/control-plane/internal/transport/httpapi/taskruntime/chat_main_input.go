package taskruntime

import (
	"context"
	"net/http"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type chatMainInputService interface {
	SubmitMainInput(context.Context, iam.Principal, workspaceagent.SubmitTurnRequest) (workspaceagent.Acceptance, error)
}

type chatMainTurnStopService interface {
	CancelMainTurn(context.Context, iam.Principal, workspaceagent.CancelTurnRequest) (workspaceagent.Turn, workspaceagent.Event, error)
}

// 主会话输入返回完整权威快照；202 只表示持久接收，实际消费状态见 Message.mainInput。
func (h *Handler) sendChatMainInput(w http.ResponseWriter, r *http.Request) {
	var request chatSendRequest
	if !body(w, r, &request) {
		return
	}
	protectPersonalChatResponse(w, request)
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	service, ok := h.services.Chat.(chatMainInputService)
	if !ok {
		unavailable(w, r, "chat.main_input.unavailable", "当前服务尚不支持主会话持续输入。")
		return
	}
	input := request.submission(key)
	if err := h.bindChatModelBrowser(r, principal, &input); err != nil {
		chatFailure(w, r, err)
		return
	}
	input.UserThreadContinuation = false
	if request.ModelSource == workspaceagent.PersonalChatModelSource {
		if !h.verifyPersonalChatBrowser(r, principal, request.WorkspaceID) {
			chatFailure(w, r, workspaceagent.ErrForbidden)
			return
		}
		input.VerifyPersonalChatBrowser(principal.SubjectID)
	}
	accepted, err := service.SubmitMainInput(r.Context(), principal, input)
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	detail, err := h.readLatestConversationDetail(r.Context(), principal, request.WorkspaceID, accepted.Conversation.ID)
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.Accepted(w, r, detail)
}

func (q chatSendRequest) submission(key string) workspaceagent.SubmitTurnRequest {
	return workspaceagent.SubmitTurnRequest{
		ReferencedMessageID: q.ReferencedMessageID, UserThreadContinuation: true, MCPSelection: q.MCPSelection, Thinking: q.Thinking,
		WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID, Text: q.Text, ProjectRole: q.ProjectRole, ProjectID: q.ProjectID,
		EmployeeID:      q.EmployeeID,
		SkillReferences: q.SkillReferences, IdempotencyKey: key, ProfileID: q.ProfileID, DesignSession: q.DesignSession,
		ActionMode: q.ActionMode, WorkMode: q.WorkMode, ConversationType: q.ConversationType, AssistantFeature: q.AssistantFeature,
		AgentBotID: q.AgentBotID, ModelRef: q.ModelRef, QuestionResponse: q.QuestionResponse, RetryTurnID: q.RetryTurnID, RuntimeID: q.RuntimeID,
		ModelSource: q.ModelSource,
	}
}

func (h *Handler) verifyPersonalChatBrowser(r *http.Request, p iam.Principal, workspace string) bool {
	if h.services.PersonalRunnerBrowser == nil {
		return false
	}
	browser, ok := h.services.PersonalRunnerBrowser(r)
	return ok && !browser.IsService() && browser.SubjectID == p.SubjectID && browser.CanAccessWorkspace(workspace)
}

func protectPersonalChatResponse(w http.ResponseWriter, q chatSendRequest) {
	if q.ModelSource == workspaceagent.PersonalChatModelSource {
		w.Header().Set("Cache-Control", "no-store")
	}
}

func (h *Handler) stopChatMainInput(w http.ResponseWriter, r *http.Request) {
	var q workspaceagent.CancelTurnRequest
	if !body(w, r, &q) {
		return
	}
	p, ok := workspace(w, r, q.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	service, ok := h.services.Chat.(chatMainTurnStopService)
	if !ok {
		unavailable(w, r, "chat.main_input.unavailable", "当前服务尚不支持单独停止主会话协调轮。")
		return
	}
	if _, _, err := service.CancelMainTurn(r.Context(), p, q); err != nil {
		chatFailure(w, r, err)
		return
	}
	detail, err := h.readLatestConversationDetail(r.Context(), p, q.WorkspaceID, q.ConversationID)
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.Accepted(w, r, detail)
}
