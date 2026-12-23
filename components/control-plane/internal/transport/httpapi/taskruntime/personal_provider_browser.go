package taskruntime

import (
	"net/http"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func (h *Handler) verifiedModelBrowser(r *http.Request, actor iam.Principal, workspace string) bool {
	if h.services.BrowserSession == nil || actor.SubjectID == "" || actor.IsService() {
		return false
	}
	browser, ok := h.services.BrowserSession(r.Context(), r)
	return ok && browser.SubjectID == actor.SubjectID && !browser.IsService() && browser.CanAccessWorkspace(workspace)
}

func (h *Handler) bindChatModelBrowser(r *http.Request, actor iam.Principal, q *workspaceagent.SubmitTurnRequest) error {
	official := q.ModelRef != nil && (llmgateway.IsPersonalProviderGateway(q.ModelRef.GatewayID) || agentbotv1.IsSandboxSubscriptionGateway(q.ModelRef.GatewayID))
	// 无显式模型的已有会话可能继承历史模型。由应用层按实际绑定决定是否需要凭证。
	inherited := q.ModelRef == nil && q.ConversationID != "" && q.ConversationType != workspaceagent.ConversationTypeAssistantChat
	if !official && !inherited {
		return nil
	}
	if h.verifiedModelBrowser(r, actor, q.WorkspaceID) {
		q.BindDirectConsoleUser(actor.SubjectID)
	} else if official {
		return workspaceagent.ErrForbidden
	}
	return nil
}
