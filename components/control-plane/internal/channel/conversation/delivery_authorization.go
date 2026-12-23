package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// DeliveryActorResolver returns the external sender whose accepted Turn
// produced a queued business result. It resolves by durable Turn identity so
// progress and terminal replies need not copy an external message id.
type DeliveryActorResolver interface {
	DeliveryActor(ctx context.Context, provider, tenantID, conversationID, turnID string) (string, error)
}

// AuthorizeDelivery revalidates authorization immediately before an outbox
// item reaches Lark. Rejection replies are exempt because they explain a
// refusal that has already happened. Flow completions have no human actor, so
// they require a current enabled chat or a known member. Every
// Turn result requires the original actor to remain active with Workspace
// access and the current execution identity to match the frozen ThreadBinding.
func (application *Application) AuthorizeDelivery(ctx context.Context, outbox Outbox) error {
	if application == nil {
		return ErrInvalid
	}
	if outbox.Kind == OutboxKindTurnRejected {
		return nil
	}
	var payload outboxPayload
	if err := json.Unmarshal(outbox.Payload, &payload); err != nil {
		return ErrInvalid
	}
	if strings.TrimSpace(payload.Provider) == "" || strings.TrimSpace(payload.TenantID) == "" {
		return ErrInvalid
	}
	if outbox.Kind == OutboxKindFlowCompleted {
		return application.authorizeFlowDelivery(ctx, payload)
	}
	if strings.TrimSpace(payload.ExternalChatID) == "" {
		return ErrInvalid
	}
	// Submission failures are rejection receipts addressed to the inbound
	// message; no Turn exists from which to recover an actor. They must remain
	// deliverable for the same reason as turn.rejected.
	if outbox.Kind == OutboxKindTurnFailed && strings.TrimSpace(payload.ExternalMessageID) != "" && strings.TrimSpace(payload.ConversationID) == "" && strings.TrimSpace(payload.TurnID) == "" {
		return nil
	}
	if !deliveryRequiresActor(outbox.Kind) {
		return nil
	}
	if application.deliveryActors == nil || strings.TrimSpace(payload.ConversationID) == "" || strings.TrimSpace(payload.TurnID) == "" {
		return ErrForbidden
	}
	sender, err := application.deliveryActors.DeliveryActor(ctx, payload.Provider, payload.TenantID, payload.ConversationID, payload.TurnID)
	if err != nil {
		return err
	}
	actor, err := application.AuthorizeActor(ctx, InboundEvent{Provider: payload.Provider, TenantID: payload.TenantID, ExternalChatID: payload.ExternalChatID, SenderExternalID: sender})
	if err != nil {
		return err
	}
	thread, err := application.repository.GetThreadBinding(ctx, ThreadLocator{Provider: payload.Provider, TenantID: payload.TenantID, ExternalChatID: payload.ExternalChatID, ExternalThreadID: payload.ExternalThreadID})
	if err != nil {
		return err
	}
	if thread.ConversationID != payload.ConversationID || thread.UserID != actor.ExecutionUserID || thread.WorkspaceID != actor.Binding.WorkspaceID || thread.AgentBotID != actor.AgentBotID {
		return ErrThreadRebound
	}
	return nil
}

func deliveryRequiresActor(kind string) bool {
	switch kind {
	case OutboxKindTurnAccepted, OutboxKindAssistantReply, OutboxKindTurnFailed, OutboxKindProgress:
		return true
	default:
		return false
	}
}

// authorizeFlowDelivery 在发送前复核编排结果的去向。会话去向必须仍启用、属于 Run
// 的工作区，并且在允许列表中；私聊还要确认绑定所有者仍能进入该工作区。成员去向
// 必须是已知发送者，并且身份仍然有效。两者都设置或都为空时拒绝。没有工作区的载荷
// 被拒绝。编排结果不以助手身份发出，所以不检查助手。
func (application *Application) authorizeFlowDelivery(ctx context.Context, payload outboxPayload) error {
	if payload.PlatformBotID != "" {
		if application.flowPlatformAuthorizer == nil {
			return ErrForbidden
		}
		locator, err := application.flowPlatformAuthorizer(ctx, payload)
		if err != nil {
			return err
		}
		if locator.Provider != payload.Provider || locator.TenantID != payload.TenantID {
			return ErrForbidden
		}
		return nil
	}
	if payload.OriginMessageID != "" {
		if application.flowOriginAuthorizer == nil {
			return ErrForbidden
		}
		return application.flowOriginAuthorizer(ctx, payload)
	}
	workspaceID := strings.TrimSpace(payload.WorkspaceID)
	if workspaceID == "" {
		return ErrForbidden
	}
	chatSet := payload.ExternalChatID != ""
	userSet := payload.ExternalUserID != ""
	switch {
	case chatSet == userSet:
		return ErrInvalid
	case userSet:
		return application.authorizeUserDelivery(ctx, payload, workspaceID)
	default:
		return application.authorizeChatDelivery(ctx, payload, workspaceID)
	}
}

func (application *Application) authorizeChatDelivery(ctx context.Context, payload outboxPayload, workspaceID string) error {
	chat, err := application.repository.GetChatBinding(ctx, payload.Provider, payload.TenantID, payload.ExternalChatID)
	if err != nil {
		return err
	}
	if !chat.Enabled || chat.WorkspaceID != workspaceID {
		return ErrForbidden
	}
	if !chat.IsGroup() {
		if err = application.ownerStillMember(ctx, chat.UserID, workspaceID); err != nil {
			return err
		}
	}
	if !application.chatAllowed(ctx, InboundEvent{Provider: payload.Provider, TenantID: payload.TenantID, ExternalChatID: payload.ExternalChatID}, workspaceID) {
		return ErrForbidden
	}
	return nil
}

func (application *Application) authorizeUserDelivery(ctx context.Context, payload outboxPayload, workspaceID string) error {
	senders, err := application.repository.ListKnownSenders(ctx, workspaceID)
	if err != nil {
		return err
	}
	if !senderKnown(senders, payload.Provider, payload.TenantID, payload.ExternalUserID) {
		return ErrForbidden
	}
	principal, err := application.identities.ResolveExternalIdentity(ctx, ExternalIdentityRef{Provider: payload.Provider, TenantID: payload.TenantID, Subject: payload.ExternalUserID})
	if err != nil {
		if errors.Is(err, ErrForbidden) || errors.Is(err, ErrNotFound) {
			return ErrForbidden
		}
		return err
	}
	if principal == nil || !principal.Active() || !principal.CanAccessWorkspace(workspaceID) {
		return ErrForbidden
	}
	return nil
}

func (application *Application) ownerStillMember(ctx context.Context, userID, workspaceID string) error {
	if application.workspaceAccess == nil || strings.TrimSpace(userID) == "" {
		return ErrForbidden
	}
	allowed, err := application.workspaceAccess.CanAccess(ctx, userID, workspaceID)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrForbidden
	}
	return nil
}
