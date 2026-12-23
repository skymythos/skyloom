package application

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/chatbridge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	botgovernance "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/governance"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	httpresponse "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type larkChannelBootstrap struct {
	BotToken                                                                                           string
	Provider, TenantID, AppID, AppSecret, Domain, OrganizationID, ConnectionID, Issuer, BotDisplayName string
}

type larkPrincipal struct{ value iam.Principal }

func (principal larkPrincipal) SubjectID() string { return principal.value.SubjectID }
func (principal larkPrincipal) Active() bool      { return principal.value.Status == iam.UserActive }
func (principal larkPrincipal) CanAccessWorkspace(workspaceID string) bool {
	return principal.value.CanAccessWorkspace(workspaceID)
}
func (principal larkPrincipal) CanManageWorkspace(workspaceID string) bool {
	return principal.value.CanManageWorkspace(workspaceID)
}

type larkIdentityResolver struct {
	identity *iam.Service
	config   larkChannelBootstrap
}

func (resolver larkIdentityResolver) ResolveExternalIdentity(ctx context.Context, reference conversation.ExternalIdentityRef) (conversation.Principal, error) {
	if resolver.identity == nil || reference.Provider != resolver.config.Provider || reference.TenantID != resolver.config.TenantID {
		return nil, conversation.ErrForbidden
	}
	principal, err := resolver.identity.ResolveLinkedPrincipal(ctx, iam.ExternalIdentityReference{OrganizationID: resolver.config.OrganizationID, ConnectionID: resolver.config.ConnectionID, Provider: resolver.config.Provider, ExternalTenantID: resolver.config.TenantID, Issuer: resolver.config.Issuer, Subject: reference.Subject})
	if err != nil {
		return nil, err
	}
	return larkPrincipal{value: principal}, nil
}

type larkAgentSubmitter struct {
	identity       *iam.Service
	agent          *workspaceagent.Application
	resolveBotName func(context.Context) string
}

func (submitter larkAgentSubmitter) SubmitWorkspaceAgentTurn(ctx context.Context, request conversation.WorkspaceAgentSubmission) (conversation.WorkspaceAgentAcceptance, error) {
	principal, err := submitter.identity.ResolveActivePrincipal(ctx, request.UserID)
	if err != nil {
		return conversation.WorkspaceAgentAcceptance{}, err
	}
	ctx = chatbridge.WithIMTurnContext(ctx, submitter.resolveBotName)
	turnReq := larkSubmitTurnRequest(request)
	turnReq.MCPSelection = integrations.AutoLarkSelectionForChannel(ctx, submitter.agent, principal, request.WorkspaceID, request.Provider, turnReq.MCPSelection)
	accepted, err := submitter.agent.SubmitTurn(ctx, principal, turnReq)
	if err != nil {
		return conversation.WorkspaceAgentAcceptance{}, err
	}
	return conversation.WorkspaceAgentAcceptance{ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID}, nil
}

// larkSubmitTurnRequest maps a direct chat submission onto the Workspace Agent
// contract: the Agent Session of the linked user.
func larkSubmitTurnRequest(request conversation.WorkspaceAgentSubmission) workspaceagent.SubmitTurnRequest {
	return workspaceagent.SubmitTurnRequest{WorkspaceID: request.WorkspaceID, ConversationID: request.ConversationID, Text: request.Text, IdempotencyKey: request.IdempotencyKey, ConversationType: workspaceagent.ConversationTypeAgentSession, AgentBotID: request.AgentBotID}
}

// larkChannelScopeResolver reports the provider and tenant bindings belong
// to. When nil the static provider/tenantID fields are used.
type larkChannelScopeResolver interface {
	Resolve(context.Context) (provider, tenantID string, ok bool)
}

type larkChannelHTTP struct {
	platformNotifications *platformIMNotifications
	repository            conversation.Repository
	agent                 *workspaceagent.Application
	// governance enforces the Workspace bindable-chat allowlist on writes. A nil
	// value keeps every chat bindable.
	governance *botgovernance.Service
	scope      larkChannelScopeResolver
	names      deliveryNameSource
	provider   string
	tenantID   string
}

// allowlisted reports whether this Workspace may bind the chat. A governance
// service that cannot answer blocks the write: a binding is an explicit
// administrative act, so an unreadable allowlist must not be treated as open.
func (handler larkChannelHTTP) allowlisted(ctx context.Context, provider, tenantID, workspaceID, externalChatID string) (bool, error) {
	if handler.governance == nil {
		return true, nil
	}
	return handler.governance.ChatAllowed(ctx, provider, tenantID, workspaceID, externalChatID)
}

// channelScope returns the provider and tenant of the active message channel.
// Without an enabled channel bindings cannot be keyed and the caller answers
// 503 so the Console can explain that the long connection is off.
func (handler larkChannelHTTP) channelScope(ctx context.Context) (string, string, bool) {
	if handler.scope != nil {
		return handler.scope.Resolve(ctx)
	}
	return handler.provider, handler.tenantID, handler.provider != "" && handler.tenantID != ""
}

type larkChatBindingBody struct {
	WorkspaceID    string `json:"workspaceId"`
	ExternalChatID string `json:"externalChatId"`
	ChatType       string `json:"chatType,omitempty"`
	AgentBotID     string `json:"agentBotId,omitempty"`
	// Revision is the optimistic-concurrency guard the Console sends when it
	// already knows the binding: 0 (or absent) means "create", any other value
	// means "replace exactly this revision". When it is absent the handler
	// still guards on the revision it read itself, so two concurrent saves
	// cannot lose one another.
	Revision *uint64 `json:"revision,omitempty"`
}

type larkChatBindingTarget struct {
	WorkspaceID    string `json:"workspaceId"`
	ExternalChatID string `json:"externalChatId"`
}

func larkBindingFailure(writer http.ResponseWriter, request *http.Request, status int, code string) {
	httpresponse.Failure(writer, request, httpresponse.Fault{Status: status, Code: code, Info: http.StatusText(status)})
}

// decodeLarkBody decodes a strict JSON body through the shared transport
// decoder and writes the failure itself: 413 for an oversized body, 400 for
// everything else (bad JSON, unknown fields, wrong content type).
func decodeLarkBody(writer http.ResponseWriter, request *http.Request, target any) bool {
	err := decode.JSONBody(request, target, 32<<10)
	if err == nil {
		return true
	}
	status := http.StatusBadRequest
	if errors.Is(err, decode.ErrBodyTooLarge) {
		status = http.StatusRequestEntityTooLarge
	}
	larkBindingFailure(writer, request, status, "lark_chat_binding_invalid")
	return false
}

// PutChatBinding saves a direct binding (caller becomes the linked user) or a
// group binding (requires Workspace management rights). A group binding is a
// flow result destination.
//
// Overwrite rules: a chat belongs to one Workspace; an existing group binding
// can only be changed by a Workspace manager and never turned into a direct
// binding; a direct binding linked to another user can only be changed by a
// Workspace manager.
func (handler larkChannelHTTP) PutChatBinding(writer http.ResponseWriter, request *http.Request) {
	principal, ok := iam.PrincipalFromContext(request.Context())
	if !ok || handler.repository == nil {
		larkBindingFailure(writer, request, http.StatusForbidden, "lark_chat_binding_forbidden")
		return
	}
	var body larkChatBindingBody
	if !decodeLarkBody(writer, request, &body) {
		return
	}
	if strings.TrimSpace(body.WorkspaceID) == "" || strings.TrimSpace(body.ExternalChatID) == "" {
		larkBindingFailure(writer, request, http.StatusBadRequest, "lark_chat_binding_invalid")
		return
	}
	workspaceID := strings.TrimSpace(body.WorkspaceID)
	if !principal.CanAccessWorkspace(workspaceID) {
		larkBindingFailure(writer, request, http.StatusForbidden, "lark_chat_binding_forbidden")
		return
	}
	chatType := conversation.ChatType(strings.TrimSpace(body.ChatType))
	if chatType == "" {
		chatType = conversation.ChatTypeDirect
	}
	if chatType != conversation.ChatTypeDirect && chatType != conversation.ChatTypeGroup {
		larkBindingFailure(writer, request, http.StatusBadRequest, "lark_chat_binding_invalid")
		return
	}
	provider, tenantID, scoped := handler.channelScope(request.Context())
	if !scoped {
		larkBindingFailure(writer, request, http.StatusServiceUnavailable, "lark_chat_binding_unavailable")
		return
	}
	now := time.Now().UTC()
	binding := conversation.ChatBinding{Provider: provider, TenantID: tenantID, ExternalChatID: strings.TrimSpace(body.ExternalChatID), ChatType: chatType, WorkspaceID: workspaceID, Enabled: true, UpdatedBy: principal.SubjectID, CreatedAt: now, UpdatedAt: now}
	existing, err := handler.repository.GetChatBinding(request.Context(), binding.Provider, binding.TenantID, binding.ExternalChatID)
	if err != nil && !errors.Is(err, conversation.ErrNotFound) {
		larkBindingFailure(writer, request, http.StatusInternalServerError, "lark_chat_binding_failed")
		return
	}
	// The write is a compare-and-swap on the revision this handler just read, so
	// the window between the read above and the write below cannot lose the
	// other administrator's change. A caller that sends its own revision is
	// additionally checked against the stored one, which catches a Console tab
	// acting on a binding it has not refreshed.
	expectedRevision := uint64(0)
	if err == nil {
		expectedRevision = existing.Revision
	}
	if body.Revision != nil && *body.Revision != expectedRevision {
		larkBindingFailure(writer, request, http.StatusConflict, "lark_chat_binding_conflict")
		return
	}
	if err == nil {
		switch {
		case existing.WorkspaceID != workspaceID:
			// A chat belongs to exactly one Workspace; rebinding across
			// Workspaces must go through delete by the owning Workspace.
			larkBindingFailure(writer, request, http.StatusConflict, "lark_chat_binding_conflict")
			return
		case existing.IsGroup() && chatType == conversation.ChatTypeDirect:
			larkBindingFailure(writer, request, http.StatusConflict, "lark_chat_binding_conflict")
			return
		case (existing.IsGroup() || existing.UserID != principal.SubjectID) && !principal.CanManageWorkspace(workspaceID):
			larkBindingFailure(writer, request, http.StatusForbidden, "lark_chat_binding_forbidden")
			return
		}
	}
	switch chatType {
	case conversation.ChatTypeDirect:
		// A direct chat is the caller's own Agent Session.
		binding.UserID, binding.AgentBotID = principal.SubjectID, strings.TrimSpace(body.AgentBotID)
		if binding.AgentBotID == "" {
			larkBindingFailure(writer, request, http.StatusBadRequest, "lark_chat_binding_invalid")
			return
		}
		if handler.agent == nil {
			larkBindingFailure(writer, request, http.StatusServiceUnavailable, "lark_chat_binding_unavailable")
			return
		}
		if _, err := handler.agent.ValidateAgentSession(request.Context(), principal, workspaceID, binding.AgentBotID); err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, workspaceagent.ErrForbidden) {
				status = http.StatusForbidden
			}
			larkBindingFailure(writer, request, status, "lark_agent_session_invalid")
			return
		}
	case conversation.ChatTypeGroup:
		if !handler.groupBinding(writer, request, principal, workspaceID, body) {
			return
		}
	}
	allowed, allowErr := handler.allowlisted(request.Context(), binding.Provider, binding.TenantID, workspaceID, binding.ExternalChatID)
	if allowErr != nil {
		larkBindingFailure(writer, request, http.StatusServiceUnavailable, "lark_chat_binding_unavailable")
		return
	}
	if !allowed {
		larkBindingFailure(writer, request, http.StatusForbidden, "lark_chat_not_allowlisted")
		return
	}
	if err := handler.repository.PutChatBinding(request.Context(), binding, expectedRevision); err != nil {
		status, code := http.StatusInternalServerError, "lark_chat_binding_failed"
		switch {
		case errors.Is(err, conversation.ErrInvalid):
			status = http.StatusBadRequest
		case errors.Is(err, conversation.ErrConflict):
			status, code = http.StatusConflict, "lark_chat_binding_conflict"
		}
		larkBindingFailure(writer, request, status, code)
		return
	}
	saved, err := handler.repository.GetChatBinding(request.Context(), binding.Provider, binding.TenantID, binding.ExternalChatID)
	if err != nil {
		larkBindingFailure(writer, request, http.StatusInternalServerError, "lark_chat_binding_failed")
		return
	}
	httpresponse.OK(writer, request, saved)
}

// groupBinding validates a group binding. A group belongs to one Workspace,
// so only a Workspace manager may bind it. It writes its own failure and
// reports false when the caller must stop.
func (handler larkChannelHTTP) groupBinding(writer http.ResponseWriter, request *http.Request, principal iam.Principal, workspaceID string, body larkChatBindingBody) bool {
	if strings.TrimSpace(body.AgentBotID) != "" {
		larkBindingFailure(writer, request, http.StatusBadRequest, "lark_chat_binding_invalid")
		return false
	}
	if !principal.CanManageWorkspace(workspaceID) {
		larkBindingFailure(writer, request, http.StatusForbidden, "lark_chat_binding_forbidden")
		return false
	}
	return true
}

// ListChatBindings returns every binding of one Workspace to its members.
func (handler larkChannelHTTP) ListChatBindings(writer http.ResponseWriter, request *http.Request) {
	principal, ok := iam.PrincipalFromContext(request.Context())
	workspaceID := strings.TrimSpace(request.URL.Query().Get("workspaceId"))
	if !ok || handler.repository == nil || !principal.CanAccessWorkspace(workspaceID) {
		larkBindingFailure(writer, request, http.StatusForbidden, "lark_chat_binding_forbidden")
		return
	}
	values, err := handler.repository.ListChatBindings(request.Context(), workspaceID)
	if err != nil {
		larkBindingFailure(writer, request, http.StatusInternalServerError, "lark_chat_binding_failed")
		return
	}
	httpresponse.List(writer, request, http.StatusOK, values, len(values))
}

// DeleteChatBinding removes a binding. Group bindings need Workspace
// management rights; a direct binding may be removed by its linked user or a
// Workspace manager.
func (handler larkChannelHTTP) DeleteChatBinding(writer http.ResponseWriter, request *http.Request) {
	principal, ok := iam.PrincipalFromContext(request.Context())
	if !ok || handler.repository == nil {
		larkBindingFailure(writer, request, http.StatusForbidden, "lark_chat_binding_forbidden")
		return
	}
	var body larkChatBindingTarget
	if !decodeLarkBody(writer, request, &body) {
		return
	}
	if strings.TrimSpace(body.WorkspaceID) == "" || strings.TrimSpace(body.ExternalChatID) == "" {
		larkBindingFailure(writer, request, http.StatusBadRequest, "lark_chat_binding_invalid")
		return
	}
	workspaceID := strings.TrimSpace(body.WorkspaceID)
	if !principal.CanAccessWorkspace(workspaceID) {
		larkBindingFailure(writer, request, http.StatusForbidden, "lark_chat_binding_forbidden")
		return
	}
	provider, tenantID, scoped := handler.channelScope(request.Context())
	if !scoped {
		larkBindingFailure(writer, request, http.StatusServiceUnavailable, "lark_chat_binding_unavailable")
		return
	}
	existing, err := handler.repository.GetChatBinding(request.Context(), provider, tenantID, strings.TrimSpace(body.ExternalChatID))
	if errors.Is(err, conversation.ErrNotFound) || err == nil && existing.WorkspaceID != workspaceID {
		larkBindingFailure(writer, request, http.StatusNotFound, "lark_chat_binding_not_found")
		return
	}
	if err != nil {
		larkBindingFailure(writer, request, http.StatusInternalServerError, "lark_chat_binding_failed")
		return
	}
	allowed := principal.CanManageWorkspace(workspaceID) || !existing.IsGroup() && existing.UserID == principal.SubjectID
	if !allowed {
		larkBindingFailure(writer, request, http.StatusForbidden, "lark_chat_binding_forbidden")
		return
	}
	if err = handler.repository.DeleteChatBinding(request.Context(), existing.Provider, existing.TenantID, existing.ExternalChatID); err != nil && !errors.Is(err, conversation.ErrNotFound) {
		larkBindingFailure(writer, request, http.StatusInternalServerError, "lark_chat_binding_failed")
		return
	}
	httpresponse.OK(writer, request, existing)
}
