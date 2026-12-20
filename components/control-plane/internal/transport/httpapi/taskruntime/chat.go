package taskruntime

import (
	"context"
	"errors"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"log/slog"
	"net/http"
	"time"

	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotpersonal"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	roleimhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/roleim"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

type chatSendRequest struct {
	EmployeeID          string                           `json:"employeeId,omitempty"`
	ReferencedMessageID string                           `json:"referencedMessageId,omitempty"`
	ProjectRole         string                           `json:"projectRole,omitempty"`
	MCPSelection        *artifactruntime.Selection       `json:"mcpSelection,omitempty"`
	Thinking            *agentbotv1.ThinkingSelection    `json:"thinking,omitempty"`
	ProjectID           string                           `json:"projectId,omitempty"`
	SkillReferences     []workspaceagent.SkillReference  `json:"skillReferences,omitempty"`
	WorkspaceID         string                           `json:"workspaceId"`
	ConversationID      string                           `json:"conversationId,omitempty"`
	Text                string                           `json:"text"`
	ProfileID           string                           `json:"profileId,omitempty"`
	DesignSession       *workspaceagent.DesignSession    `json:"designSession,omitempty"`
	ActionMode          workspaceagent.ActionMode        `json:"actionMode,omitempty"`
	WorkMode            workspaceagent.WorkMode          `json:"workMode,omitempty"`
	ConversationType    workspaceagent.ConversationType  `json:"conversationType,omitempty"`
	AssistantFeature    workspaceagent.AssistantFeature  `json:"assistantFeature,omitempty"`
	QuestionResponse    *workspaceagent.QuestionResponse `json:"questionResponse,omitempty"`
	AgentBotID          string                           `json:"agentBotId,omitempty"`
	ModelRef            *workspaceagent.ModelRef         `json:"modelRef,omitempty"`
	ModelSource         string                           `json:"modelSource,omitempty"`
	RetryTurnID         string                           `json:"retryTurnId,omitempty"`
	RuntimeID           string                           `json:"runtimeId,omitempty"`
}

func (h *Handler) getChatActionMode(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "conversationId"})
	if !ok {
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok || !h.requireChat(w, r) {
		return
	}
	value, err := h.services.Chat.GetActionModeSettings(r.Context(), principal, values.String("workspaceId"), values.String("conversationId"))
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) updateChatActionMode(w http.ResponseWriter, r *http.Request) {
	var request workspaceagent.UpdateActionModeRequest
	if !body(w, r, &request) {
		return
	}
	resolved, ok := workspace(w, r, request.WorkspaceID)
	if request.Scope == workspaceagent.ActionModeScopeWorkspaceMaximum {
		resolved, ok = workspaceAdmin(w, r, request.WorkspaceID)
	}
	if !ok || !h.requireChat(w, r) {
		return
	}
	value, err := h.services.Chat.UpdateActionMode(r.Context(), resolved, request)
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

type chatProposalDecisionRequest struct {
	WorkspaceID      string                          `json:"workspaceId"`
	ProposalID       string                          `json:"proposalId"`
	Decision         workspaceagent.ProposalDecision `json:"decision"`
	ExpectedRevision uint64                          `json:"expectedRevision"`
}

type chatActionFormRequest struct {
	WorkspaceID      string                      `json:"workspaceId"`
	ProposalID       string                      `json:"proposalId"`
	ExpectedRevision uint64                      `json:"expectedRevision"`
	Result           workspaceagent.ActionResult `json:"result"`
}

func (h *Handler) listConversations(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r,
		decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "conversationType"}, decode.Field{Name: "archived"}, decode.Field{Name: "page"}, decode.Field{Name: "size"},
	)
	if !ok {
		return
	}
	page, err := values.Pagination()
	if err != nil {
		invalid(w, r)
		return
	}
	archivedOnly, validArchived := parseOptionalArchivedQuery(values.String("archived"))
	if !validArchived {
		invalid(w, r)
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok || !h.requireChat(w, r) {
		return
	}
	kind := workspaceagent.ConversationType(values.String("conversationType"))
	if archivedOnly {
		items, readErr := readArchivedConversationPage(r.Context(), h.services.Chat, principal, values.String("workspaceId"), kind, page)
		if readErr != nil {
			chatFailure(w, r, readErr)
			return
		}
		response.List(w, r, http.StatusOK, items.Items, items.Total)
		return
	}
	items, err := readPersonalConversationPage(r.Context(), h.services.Chat, principal, values.String("workspaceId"), kind, page)
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, items.Items, items.Total)
}

type chatCollaborationReconciler interface {
	ReconcileCollaboration(context.Context, iam.Principal) error
}

func (h *Handler) getConversation(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "conversationId", Required: true})
	if !ok {
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok || !h.requireChat(w, r) {
		return
	}
	if reconciler, ok := h.services.Chat.(chatCollaborationReconciler); ok {
		reconcileCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		_ = reconciler.ReconcileCollaboration(reconcileCtx, principal)
		cancel()
	}
	value, err := h.services.Chat.GetConversation(r.Context(), principal, values.String("workspaceId"), values.String("conversationId"))
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) prepareConversation(w http.ResponseWriter, r *http.Request) {
	var request workspaceagent.PrepareConversationRequest
	if !body(w, r, &request) {
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	service, ok := h.services.Chat.(chatConversationPreparationService)
	if !ok {
		unavailable(w, r, "chat.unavailable", "Chat service is unavailable.")
		return
	}
	request.IdempotencyKey = key
	ctx := r.Context()
	if h.verifiedModelBrowser(r, principal, request.WorkspaceID) {
		ctx = workspaceagent.WithVerifiedChatModelBrowser(ctx, principal.SubjectID)
	}
	value, err := service.PrepareConversation(ctx, principal, request)
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) renameConversation(w http.ResponseWriter, r *http.Request) {
	var request workspaceagent.RenameConversationRequest
	if !body(w, r, &request) {
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	service, ok := h.services.Chat.(ChatConversationLifecycleService)
	if !ok {
		unavailable(w, r, "chat.unavailable", "Chat service is unavailable.")
		return
	}
	value, err := service.RenameConversation(r.Context(), principal, request)
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) deleteConversation(w http.ResponseWriter, r *http.Request) {
	var request workspaceagent.DeleteConversationRequest
	if !body(w, r, &request) {
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	service, ok := h.services.Chat.(ChatConversationLifecycleService)
	if !ok {
		unavailable(w, r, "chat.unavailable", "Chat service is unavailable.")
		return
	}
	if err := service.DeleteConversation(r.Context(), principal, request); err != nil {
		if errors.Is(err, workspaceagent.ErrTurnActive) {
			fail(w, r, http.StatusConflict, "chat.conversation.active", "Wait for the active conversation work to finish before deleting it.")
			return
		}
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"deleted": true})
}

func (h *Handler) sendChat(w http.ResponseWriter, r *http.Request) {
	var request chatSendRequest
	if !chatBody(w, r, &request) {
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
	input := request.submission(key)
	if err := h.bindChatModelBrowser(r, principal, &input); err != nil {
		chatFailure(w, r, err)
		return
	}
	if request.ModelSource == workspaceagent.PersonalChatModelSource {
		if !h.verifyPersonalChatBrowser(r, principal, request.WorkspaceID) {
			chatFailure(w, r, workspaceagent.ErrForbidden)
			return
		}
		input.VerifyPersonalChatBrowser(principal.SubjectID)
	}
	accepted, err := h.services.Chat.SubmitTurn(r.Context(), principal, input)
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	value, err := h.readLatestConversationDetail(r.Context(), principal, request.WorkspaceID, accepted.Conversation.ID)
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.Accepted(w, r, value)
}

func (h *Handler) decideProposal(w http.ResponseWriter, r *http.Request) {
	var request chatProposalDecisionRequest
	if !body(w, r, &request) {
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	value, err := h.services.Chat.DecideProposal(r.Context(), principal, workspaceagent.DecideProposalRequest{
		WorkspaceID: request.WorkspaceID, ProposalID: request.ProposalID, Decision: request.Decision,
		ExpectedRevision: request.ExpectedRevision, IdempotencyKey: key,
	})
	if err != nil {
		chatProposalFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) completeActionForm(w http.ResponseWriter, r *http.Request) {
	var request chatActionFormRequest
	if !body(w, r, &request) {
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	value, err := h.services.Chat.CompleteActionForm(r.Context(), principal, workspaceagent.CompleteActionFormRequest{
		WorkspaceID: request.WorkspaceID, ProposalID: request.ProposalID, ExpectedRevision: request.ExpectedRevision,
		IdempotencyKey: key, Result: request.Result,
	})
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) cancelChatTurn(w http.ResponseWriter, r *http.Request) {
	var request workspaceagent.CancelTurnRequest
	if !body(w, r, &request) {
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	if request.CollaborationRootID != "" {
		if h.services.CollaborationRuns == nil || request.CollaborationRevision < 1 {
			chatFailure(w, r, workspaceagent.ErrInvalid)
			return
		}
		if err := h.services.CollaborationRuns.ControlRun(r.Context(), principal, roleimhttp.RunControl{WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, RootID: request.CollaborationRootID, Revision: request.CollaborationRevision, Action: "cancel"}); err != nil && !errors.Is(err, collaborationrun.ErrRootNotActive) && !errors.Is(err, collaborationrun.ErrNotFound) {
			chatFailure(w, r, err)
			return
		}
	}
	direct := false
	var current workspaceagent.Turn
	if detail, readErr := h.services.Chat.GetConversation(r.Context(), principal, request.WorkspaceID, request.ConversationID); readErr == nil {
		for _, turn := range detail.Turns {
			if turn.ID == request.TurnID {
				current = turn
				break
			}
		}
		for _, message := range detail.Messages {
			if message.TurnID == request.TurnID && message.Action == "role_agent_dispatch" {
				direct = true
				break
			}
		}
	}
	if direct && current.Status == workspaceagent.TurnCanceled && current.Revision == request.ExpectedRevision+1 && h.services.RoleAgents != nil {
		if err := h.services.RoleAgents.CancelDirect(r.Context(), principal, request.WorkspaceID, request.ConversationID, request.TurnID); err != nil && !errors.Is(err, collaboration.ErrNotFound) {
			roleAgentFailure(w, r, err)
			return
		}
		response.OK(w, r, cancelTurnResponse{Turn: current, Event: nil})
		return
	}
	turn, event, err := h.services.Chat.CancelTurn(r.Context(), principal, request)
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	if direct && h.services.RoleAgents != nil {
		if err = h.services.RoleAgents.CancelDirect(r.Context(), principal, request.WorkspaceID, request.ConversationID, request.TurnID); err != nil && !errors.Is(err, collaboration.ErrNotFound) {
			roleAgentFailure(w, r, err)
			return
		}
	}
	response.OK(w, r, cancelTurnResponse{Turn: turn, Event: &event})
}

func (h *Handler) listConversationFiles(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "conversationId", Required: true}, decode.Field{Name: "scope", Required: true})
	if !ok {
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok || !h.requireChat(w, r) {
		return
	}
	value, err := h.services.Chat.ListConversationFiles(r.Context(), principal, values.String("workspaceId"), values.String("conversationId"), conversationworkspace.Scope(values.String("scope")))
	if err != nil {
		conversationFileFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) readConversationFile(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r,
		decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "conversationId", Required: true}, decode.Field{Name: "scope", Required: true},
		decode.Field{Name: "path", Required: true}, decode.Field{Name: "offset", Required: true}, decode.Field{Name: "limit", Required: true},
	)
	if !ok {
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok || !h.requireChat(w, r) {
		return
	}
	offset, limit, valid := chunkRange(values.String("offset"), values.String("limit"), 1, conversationworkspace.MaxReadChunk)
	if !valid {
		invalid(w, r)
		return
	}
	value, err := h.services.Chat.ReadConversationFile(r.Context(), principal, values.String("workspaceId"), values.String("conversationId"), conversationworkspace.Scope(values.String("scope")), values.String("path"), offset, limit)
	if err != nil {
		conversationFileFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) listConversationRepositories(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "conversationId", Required: true})
	if !ok {
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok || !h.requireChat(w, r) {
		return
	}
	reviewer, ok := h.services.Chat.(chatRepositoryReviewer)
	if !ok {
		conversationRepositoryReviewFailure(w, r, conversationworkspace.ErrUnavailable)
		return
	}
	value, err := reviewer.ListConversationRepositories(r.Context(), principal, values.String("workspaceId"), values.String("conversationId"))
	if err != nil {
		conversationRepositoryReviewFailure(w, r, err)
		return
	}
	if value.Repositories == nil {
		value.Repositories = []conversationworkspace.Repository{}
	}
	response.OK(w, r, value)
}

func (h *Handler) conversationRepositoryChanges(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "conversationId", Required: true}, decode.Field{Name: "repository", Required: true})
	if !ok {
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok || !h.requireChat(w, r) {
		return
	}
	reviewer, ok := h.services.Chat.(chatRepositoryReviewer)
	if !ok {
		conversationRepositoryReviewFailure(w, r, conversationworkspace.ErrUnavailable)
		return
	}
	value, err := reviewer.ConversationRepositoryChanges(r.Context(), principal, values.String("workspaceId"), values.String("conversationId"), values.String("repository"))
	if err != nil {
		conversationRepositoryReviewFailure(w, r, err)
		return
	}
	if value.Files == nil {
		value.Files = []conversationworkspace.RepositoryFileChange{}
	}
	response.OK(w, r, value)
}

func (h *Handler) conversationRepositoryDiff(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "conversationId", Required: true}, decode.Field{Name: "repository", Required: true}, decode.Field{Name: "path", Required: true})
	if !ok {
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok || !h.requireChat(w, r) {
		return
	}
	reviewer, ok := h.services.Chat.(chatRepositoryReviewer)
	if !ok {
		conversationRepositoryReviewFailure(w, r, conversationworkspace.ErrUnavailable)
		return
	}
	value, err := reviewer.ConversationRepositoryDiff(r.Context(), principal, values.String("workspaceId"), values.String("conversationId"), values.String("repository"), values.String("path"))
	if err != nil {
		conversationRepositoryReviewFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) startConversationRepositoryClone(w http.ResponseWriter, r *http.Request) {
	var request workspaceagent.RepositoryCloneStartRequest
	if !body(w, r, &request) {
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	value, err := h.services.Chat.StartConversationRepositoryClone(r.Context(), principal, request)
	if err != nil {
		conversationRepositoryCloneFailure(w, r, err)
		return
	}
	response.Accepted(w, r, value)
}

func (h *Handler) listConversationRepositoryClones(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "conversationId", Required: true})
	if !ok {
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok || !h.requireChat(w, r) {
		return
	}
	jobs, err := h.services.Chat.ListConversationRepositoryClones(r.Context(), principal, values.String("workspaceId"), values.String("conversationId"))
	if err != nil {
		conversationRepositoryCloneFailure(w, r, err)
		return
	}
	if jobs == nil {
		jobs = []workspaceagent.RepositoryCloneJob{}
	}
	response.OK(w, r, struct {
		Jobs []workspaceagent.RepositoryCloneJob `json:"jobs"`
	}{jobs})
}

func (h *Handler) cloneConversationRepository(w http.ResponseWriter, r *http.Request) {
	var request conversationworkspace.RepositoryCloneRequest
	if !body(w, r, &request) {
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	budget, budgetErr := clonebudget.LoadBudget()
	if resolver, ok := h.services.Chat.(interface {
		ConversationCloneBudget(context.Context, iam.Principal, string, string) (clonebudget.Budget, error)
	}); ok {
		budget, budgetErr = resolver.ConversationCloneBudget(r.Context(), principal, request.WorkspaceID, request.ConversationID)
	}
	if budgetErr != nil {
		conversationRepositoryCloneFailure(w, r, conversationworkspace.ErrCloneFailed)
		return
	}
	request.BudgetTotal = budget.Total.String()
	// 仅同步 clone 延长写响应期限；普通 API 继续使用服务器的较短期限。
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(budget.JobTimeout())); err != nil && !errors.Is(err, http.ErrNotSupported) {
		conversationRepositoryCloneFailure(w, r, conversationworkspace.ErrCloneFailed)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), budget.JobTimeout())
	defer cancel()
	value, err := h.services.Chat.CloneConversationRepository(ctx, principal, request)
	if err != nil {
		conversationRepositoryCloneFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) requireChat(w http.ResponseWriter, r *http.Request) bool {
	if h.services.Chat == nil {
		unavailable(w, r, "chat.unavailable", "Chat service is unavailable.")
		return false
	}
	return true
}

func chatFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, skybotpersonal.ErrRetired):
		fail(w, r, http.StatusGone, "skybot.personal_runner.retired", "Choose a model configured with a personal API key in the Sandbox.")
	case errors.Is(err, workspaceagent.ErrSandboxModelRequired):
		fail(w, r, http.StatusConflict, "chat.sandbox_model_required", "此会话此前使用本机订阅。请选择可在 Sandbox 中使用的模型。")
	case errors.Is(err, workspaceagent.ErrMessageReferenceInvalid):
		fail(w, r, http.StatusBadRequest, "chat.message_reference_invalid", "引用的消息不可用，请重新选择当前会话中的消息。")
	case errors.Is(err, workspaceagent.ErrMainInputUnsupported):
		fail(w, r, http.StatusConflict, "chat.main_input.unsupported", "当前执行尚不支持持续输入，请等待它结束后继续；当前工作未被取消。")
	case errors.Is(err, workspaceagent.ErrMainInputConfiguration):
		fail(w, r, http.StatusConflict, "chat.main_input.configuration_conflict", "运行中的输入须沿用当前模型和执行配置，请在本轮结束后切换。")
	case errors.Is(err, workspaceagent.ErrModelProtocolChangeRequiresNewConversation):
		fail(w, r, http.StatusConflict, "chat.model_protocol_change_requires_new_conversation", "当前会话的模型协议已固定，请新建会话后切换此模型。")
	case errors.Is(err, workspaceagent.ErrModelRuntimeUnconfigured):
		fail(w, r, http.StatusUnprocessableEntity, "chat.model_runtime_unconfigured", "The execution CLI is not configured. Check the Agent Bot execution binding.")
	case errors.Is(err, workspaceagent.ErrModelRuntimeUnavailable):
		fail(w, r, http.StatusUnprocessableEntity, "chat.model_runtime_unavailable", "The execution CLI is incompatible with the model protocols or required token capacities are missing. Check the model capabilities.")
	case errors.Is(err, workspaceagent.ErrSandboxSubscriptionChanged):
		fail(w, r, http.StatusConflict, "chat.sandbox_subscription_changed", "此会话绑定的 Qwen 订阅已变更。请新建会话使用当前订阅。")
	case errors.Is(err, workspaceagent.ErrSandboxSubscriptionUnavailable):
		fail(w, r, http.StatusUnprocessableEntity, "chat.sandbox_subscription_unavailable", "Qwen 订阅或所选模型当前不可用。请在连接器中检查云端 Sandbox 的登录状态。")
	case errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable):
		fail(w, r, http.StatusUnprocessableEntity, "chat.personal_credential_required", "个人模型凭据未配置或已不可用，请在连接器中配置自己的 API Key 后重试。")
	case errors.Is(err, workspaceagent.ErrLocalCLIApproval):
		fail(w, r, http.StatusConflict, "chat.local_cli_approval_unsupported", "该本机 CLI 不支持页面逐次审批。请使用 Codex，或在 Workspace 允许时选择自动模式并在本机显式授权。")
	case errors.Is(err, workspaceagent.ErrLocalCLIAuthorization):
		fail(w, r, http.StatusConflict, "chat.local_cli_authorization_required", "此 CLI 尚未获准自动执行。请在本机使用 setup --allow-unattended 明确授权；若使用 Codex，可将操作授权切换为每次确认。")
	case errors.Is(err, workspaceagent.ErrLocalCLIUnavailable):
		fail(w, r, http.StatusConflict, "chat.local_cli_unavailable", "本机 CLI 或托管项目不可用，请在本机检查 CLI 安装并重新连接 Connector。")
	case errors.Is(err, workspaceagent.ErrExecutionEnvironment):
		fail(w, r, http.StatusConflict, "chat.execution_environment_conflict", "此会话或项目已绑定其他执行环境，请回到原环境继续，或新建会话。")
	case errors.Is(err, workspaceagent.ErrConversationNotReady):
		fail(w, r, http.StatusConflict, "chat.preparation_not_ready", "会话所需资源尚未准备好，请检查准备进度后重试。")
	case errors.Is(err, workspaceagent.ErrCapabilityUnavailable):
		fail(w, r, http.StatusConflict, "chat.capability_unavailable", "当前执行环境尚不支持此操作，或所选 CLI 不可用。")
	case errors.Is(err, workspaceagent.ErrSandboxWaking):
		unavailable(w, r, "chat.sandbox_waking", "个人开发沙箱正在唤醒中，会话就绪后将自动加载。")
	case errors.Is(err, workspaceagent.ErrSandboxRecoveryRequired):
		fail(w, r, http.StatusConflict, "chat.sandbox_recovery_required", "个人开发沙箱需要恢复或清理后才能继续使用，请前往个人沙箱设置处理。")
	case errors.Is(err, workspaceagent.ErrAgentServerUnavailable), errors.Is(err, conversationworkspace.ErrUnavailable):
		unavailable(w, r, "chat.agent_server_unavailable", "开发机暂不可用，请恢复连接后重试；Agent 会话历史保存在开发机中。")

	case errors.Is(err, workspaceagent.ErrSidecarCapacity):
		fail(w, r, http.StatusTooManyRequests, "chat.sidecar_capacity", "Too many side chats are active; retry shortly.")
	case errors.Is(err, workspaceagent.ErrSidecarStartFailed):
		unavailable(w, r, "chat.sidecar_start_failed", "The temporary Agent Session could not start.")
	case errors.Is(err, workspaceagent.ErrSidecarReadOnly):
		fail(w, r, http.StatusConflict, "chat.sidecar_read_only_unsupported", "This Agent runtime does not support read-only side chat.")
	case errors.Is(err, workspaceagent.ErrWorkModeUnsupported):
		fail(w, r, http.StatusConflict, "chat.work_mode_unsupported", "This Agent runtime does not support the selected work mode.")
	case errors.Is(err, workspaceagent.ErrInvalid):
		invalid(w, r)
	case errors.Is(err, workspaceagent.ErrForbidden), errors.Is(err, workspaceagent.ErrWorkspaceMismatch):
		fail(w, r, http.StatusForbidden, "chat.forbidden", "The Chat operation is forbidden.")
	case errors.Is(err, llmgateway.ErrNotFound):
		fail(w, r, http.StatusUnprocessableEntity, "chat.platform_model_unconfigured", "Platform Chat Agent model is not configured.")
	case errors.Is(err, workspaceagent.ErrNotFound):
		fail(w, r, http.StatusNotFound, "chat.not_found", "The Chat resource was not found.")
	case errors.Is(err, workspaceagent.ErrConflict), errors.Is(err, conversationworkspace.ErrConflict), errors.Is(err, workspaceagent.ErrTurnActive), errors.Is(err, workspaceagent.ErrInvalidTransition), errors.Is(err, collaborationrun.ErrConflict):
		fail(w, r, http.StatusConflict, "chat.conflict", "The Chat resource changed; refresh and retry.")
	case errors.Is(err, workspaceagent.ErrIdempotencyConflict):
		fail(w, r, http.StatusConflict, "chat.idempotency_conflict", "The idempotency key belongs to a different Chat request.")
	case errors.Is(err, workspaceagent.ErrJobUnavailable):
		unavailable(w, r, "chat.job_unavailable", "The Chat job is unavailable.")
	case errors.Is(err, personalmemory.ErrUnavailable), errors.Is(err, store.ErrUnavailable):
		unavailable(w, r, "chat.memory_unavailable", "记忆服务暂不可用，请联系平台管理员检查配置。")
	default:
		slog.Error("chat operation failed", "method", r.Method, "path", r.URL.Path, "error", err)
		fail(w, r, http.StatusInternalServerError, "chat.operation_failed", "The Chat operation failed.")
	}
}

func conversationFileFailure(w http.ResponseWriter, r *http.Request, err error) {
	if runtimeError, ok := errors.AsType[*conversationworkspace.RuntimeCodeError](err); ok {
		fail(w, r, runtimeError.Status, runtimeError.Code, "The file command state requires reconciliation or retry after authorization.")
		return
	}
	switch {
	case errors.Is(err, conversationworkspace.ErrConflict):
		fail(w, r, http.StatusConflict, "chat.session_file_conflict", "文件已变化或目标路径存在，请刷新并比较后重试。")
	case errors.Is(err, conversationworkspace.ErrInvalid):
		invalid(w, r)
	case errors.Is(err, workspaceagent.ErrForbidden), errors.Is(err, workspaceagent.ErrWorkspaceMismatch), errors.Is(err, conversationworkspace.ErrForbidden):
		fail(w, r, http.StatusForbidden, "chat.session_files_forbidden", "The Conversation files are not accessible.")
	case errors.Is(err, workspaceagent.ErrNotFound), errors.Is(err, conversationworkspace.ErrNotFound):
		fail(w, r, http.StatusNotFound, "chat.session_files_not_found", "The Conversation workspace or file was not found.")
	case errors.Is(err, workspaceagent.ErrSandboxWaking):
		unavailable(w, r, "chat.sandbox_waking", "个人开发沙箱正在唤醒中，会话就绪后将自动加载。")
	case errors.Is(err, workspaceagent.ErrSandboxRecoveryRequired):
		fail(w, r, http.StatusConflict, "chat.sandbox_recovery_required", "个人开发沙箱需要恢复或清理后才能继续使用，请前往个人沙箱设置处理。")
	case errors.Is(err, conversationworkspace.ErrUnavailable), errors.Is(err, workspaceagent.ErrAgentServerUnavailable):
		unavailable(w, r, "chat.session_files_unavailable", "Start the personal Development Environment to access Conversation files.")
	case errors.Is(err, workspaceagent.ErrCapabilityUnavailable):
		fail(w, r, http.StatusConflict, "chat.session_files_not_supported", "Platform Assistant conversations do not have a Session workspace.")
	default:
		fail(w, r, http.StatusInternalServerError, "chat.session_files_failed", "The Conversation files could not be loaded.")
	}
}

func conversationRepositoryReviewFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, conversationworkspace.ErrInvalid), errors.Is(err, workspaceagent.ErrInvalid):
		invalid(w, r)
	case errors.Is(err, workspaceagent.ErrForbidden), errors.Is(err, workspaceagent.ErrWorkspaceMismatch), errors.Is(err, conversationworkspace.ErrForbidden):
		fail(w, r, http.StatusForbidden, "chat.session_repository_forbidden", "The Conversation repository is not accessible.")
	case errors.Is(err, workspaceagent.ErrNotFound), errors.Is(err, conversationworkspace.ErrNotFound):
		fail(w, r, http.StatusNotFound, "chat.session_repository_not_found", "The Conversation repository or file was not found.")
	case errors.Is(err, workspaceagent.ErrCapabilityUnavailable):
		fail(w, r, http.StatusConflict, "chat.session_repository_not_supported", "Platform Assistant conversations do not have a Session workspace.")
	case errors.Is(err, conversationworkspace.ErrUnavailable):
		unavailable(w, r, "chat.session_repository_unavailable", "Start or update the personal Development Environment to review repositories.")
	default:
		fail(w, r, http.StatusInternalServerError, "chat.session_repository_failed", "The Conversation repository review could not be loaded.")
	}
}

func conversationRepositoryCloneFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, conversationworkspace.ErrInvalid), errors.Is(err, workspaceagent.ErrInvalid):
		fail(w, r, http.StatusBadRequest, "chat.repository_clone_invalid", "The repository clone request is invalid.")
	case errors.Is(err, workspaceagent.ErrForbidden), errors.Is(err, workspaceagent.ErrWorkspaceMismatch), errors.Is(err, conversationworkspace.ErrForbidden):
		fail(w, r, http.StatusForbidden, "chat.session_files_forbidden", "The Conversation workspace is not accessible.")
	case errors.Is(err, workspaceagent.ErrNotFound), errors.Is(err, conversationworkspace.ErrNotFound):
		fail(w, r, http.StatusNotFound, "chat.session_files_not_found", "The Conversation workspace was not found.")
	case errors.Is(err, workspaceagent.ErrCapabilityUnavailable):
		fail(w, r, http.StatusConflict, "chat.session_files_not_supported", "Platform Assistant conversations do not have a Session workspace.")
	case errors.Is(err, workspaceagent.ErrConflict):
		fail(w, r, http.StatusConflict, "chat.repository_clone_conflict", "The clone request conflicts with an active task or idempotency key.")
	case errors.Is(err, conversationworkspace.ErrCloneExisting):
		fail(w, r, http.StatusConflict, "chat.repository_clone_existing", "The repository directory already exists.")
	case errors.Is(err, conversationworkspace.ErrCloneAuthentication):
		fail(w, r, http.StatusUnauthorized, "chat.repository_clone_authentication", "The Git service rejected the personal credential.")
	case errors.Is(err, conversationworkspace.ErrCloneHostKey):
		fail(w, r, http.StatusUnprocessableEntity, "chat.repository_clone_host_key", "The SSH host key could not be verified.")
	case errors.Is(err, conversationworkspace.ErrCloneNetwork):
		fail(w, r, http.StatusBadGateway, "chat.repository_clone_network", "The Git service could not be reached.")
	case errors.Is(err, conversationworkspace.ErrCloneRuntimeUpgradeRequired):
		fail(w, r, http.StatusConflict, "chat.repository_clone_runtime_upgrade_required", "Update the personal Development Environment runtime to enable repository egress.")
	case errors.Is(err, conversationworkspace.ErrCloneTimeout):
		fail(w, r, http.StatusGatewayTimeout, "chat.repository_clone_timeout", "The repository clone timed out.")
	case errors.Is(err, conversationworkspace.ErrUnavailable):
		unavailable(w, r, "chat.session_files_unavailable", "Start the personal Development Environment to clone a repository.")
	default:
		fail(w, r, http.StatusInternalServerError, "chat.repository_clone_failed", "The repository could not be cloned.")
	}
}
