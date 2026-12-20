package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"hash/fnv"
	"log/slog"
	"strings"
	"sync"
	"time"
)

type Application struct {
	flowOriginAuthorizer   func(context.Context, outboxPayload) error
	flowPlatformAuthorizer func(context.Context, outboxPayload) (ChatLocator, error)
	repository             Repository
	identities             ExternalIdentityResolver
	submitter              WorkspaceAgentSubmitter
	allowlist              ChatAllowlist
	workspaceAccess        WorkspaceAccess
	deliveryActors         DeliveryActorResolver
	logger                 *slog.Logger
	now                    func() time.Time
	threadLock             [64]sync.Mutex
}

// SetDeliveryActorResolver enables delivery-time actor revalidation for queued
// business results. Until installed, those deliveries fail closed.
func (application *Application) SetDeliveryActorResolver(resolver DeliveryActorResolver) {
	if application != nil {
		application.deliveryActors = resolver
	}
}

func NewApplication(repository Repository, identities ExternalIdentityResolver, submitter WorkspaceAgentSubmitter) (*Application, error) {
	if repository == nil || identities == nil || submitter == nil {
		return nil, ErrInvalid
	}
	return &Application{repository: repository, identities: identities, submitter: submitter, logger: slog.Default(), now: func() time.Time { return time.Now().UTC() }}, nil
}

// SetChatAllowlist enables the Workspace bindable-chat allowlist. Authorization
// fails closed until this dependency is installed.
func (application *Application) SetChatAllowlist(allowlist ChatAllowlist) {
	if application != nil {
		application.allowlist = allowlist
	}
}

// SetWorkspaceAccess 在发送私聊结果前复核绑定所有者是否仍能进入工作区。
// 未安装时私聊投递失败关闭。
func (application *Application) SetWorkspaceAccess(access WorkspaceAccess) {
	if application != nil {
		application.workspaceAccess = access
	}
}

// SetLogger replaces the logger used for handled submission failures.
func (application *Application) SetLogger(logger *slog.Logger) {
	if application != nil && logger != nil {
		application.logger = logger
	}
}

// User-facing texts for replies that are not produced by a Turn. They never
// embed internal error text.
const (
	replyTextSubmitFailed       = "任务提交失败，请稍后重试。"
	replyTextDirectChatNotBound = "此私聊尚未绑定 Workspace 和 AgentBot，请先完成私聊接入配置。"
	replyTextChatNotAllowlisted = "该会话不在本 Workspace 的可用名单内，请联系 Workspace 管理员。"
	// replyTextChatDisabled answers a chat whose binding is disabled. A bound
	// chat must never go silent: silence reads as an outage and the member
	// retries forever.
	replyTextChatDisabled = "该私聊的接入已停用，暂时无法处理消息。请联系 Workspace 管理员。"
	// replyTextPrincipalForbidden answers a sender this channel cannot map onto
	// an active platform user with access to the Workspace. Which check failed
	// (no link, disabled user, no Workspace access) stays internal.
	replyTextPrincipalForbidden = "无法识别你的平台身份，请联系 Workspace 管理员确认账号绑定与权限。"
)

type InboundResult struct {
	ConversationID string
	TurnID         string
	Replayed       bool
	Rejected       bool
	// Ignored is set for group messages that neither opened nor continued a
	// thread session (the bot was not mentioned, the group is not bound or
	// the mention carried no text). Reason carries the code.
	Ignored bool
	Reason  string
}

// AuthorizedActor is the current platform identity and execution route of one
// external chat action. UserID identifies the human actor; ExecutionUserID and
// AgentBotID identify the principal and AgentBot that may execute after the
// binding is revalidated. Only a personal direct chat executes here, so the
// execution user is always the actor.
type AuthorizedActor struct {
	UserID             string
	Binding            ChatBinding
	CanManageWorkspace bool
	ExecutionUserID    string
	AgentBotID         string
}

// AuthorizeActor revalidates the current sender, chat binding and allowlist
// without creating a receipt, Thread or Turn. The stored ChatBinding is
// authoritative; event.ChatType and message text are ignored so card callbacks
// can reuse this boundary. Unknown, disabled, unallowlisted or inaccessible
// chats are rejected before any execution identity is returned. A group binding
// is a flow result destination and never routes member messages.
func (application *Application) AuthorizeActor(ctx context.Context, event InboundEvent) (AuthorizedActor, error) {
	if application == nil || strings.TrimSpace(event.Provider) == "" || strings.TrimSpace(event.TenantID) == "" || strings.TrimSpace(event.ExternalChatID) == "" || strings.TrimSpace(event.SenderExternalID) == "" {
		return AuthorizedActor{}, ErrInvalid
	}
	chat, err := application.repository.GetChatBinding(ctx, event.Provider, event.TenantID, event.ExternalChatID)
	// 缺少路由时尚未检查身份；单独返回，避免提示已登录用户反复绑定账号。
	if errors.Is(err, ErrNotFound) {
		return AuthorizedActor{}, ErrChatNotBound
	}
	if err != nil {
		return AuthorizedActor{}, err
	}
	principal, err := application.identities.ResolveExternalIdentity(ctx, ExternalIdentityRef{Provider: event.Provider, TenantID: event.TenantID, Subject: event.SenderExternalID})
	if err != nil {
		return AuthorizedActor{}, err
	}
	if principal == nil || !principal.Active() || !principal.CanAccessWorkspace(chat.WorkspaceID) {
		return AuthorizedActor{}, ErrForbidden
	}
	if !application.chatAllowed(ctx, event, chat.WorkspaceID) {
		return AuthorizedActor{}, ErrChatNotAllowlisted
	}
	if chat.IsGroup() {
		return AuthorizedActor{}, ErrGroupNotBound
	}
	if !chat.Enabled {
		return AuthorizedActor{}, ErrChatDisabled
	}
	actor := AuthorizedActor{UserID: principal.SubjectID(), Binding: chat, ExecutionUserID: chat.UserID, AgentBotID: chat.AgentBotID}
	if manager, ok := principal.(WorkspaceManager); ok {
		actor.CanManageWorkspace = manager.CanManageWorkspace(chat.WorkspaceID)
	}
	if actor.UserID != chat.UserID {
		return AuthorizedActor{}, ErrForbidden
	}
	return actor, nil
}

// inboundRoute is the resolved execution identity of one message: who the
// Turn runs as and whether this message opens a new thread session.
type inboundRoute struct {
	binding   ThreadBinding
	newThread bool
}

// HandleInbound is a small, restart-safe state machine:
// received -> (rejected | ignored | message pending -> submitted | failed).
// Pending messages keep the same submit key after a crash, so the Workspace
// Agent port converges. Group messages never produce a Turn here — Fusion Bot
// serves groups through the platform channel — so they are dropped before any
// receipt is written: a busy group must not fill the receipt table with noise.
func (application *Application) HandleInbound(ctx context.Context, event InboundEvent) (InboundResult, error) {
	if application == nil || !event.Valid() {
		return InboundResult{}, ErrInvalid
	}
	now := application.now().UTC()
	locator := ThreadLocator{Provider: event.Provider, TenantID: event.TenantID, ExternalChatID: event.ExternalChatID, ExternalThreadID: event.ExternalThreadID}
	if event.ChatType == ChatTypeGroup {
		return InboundResult{Ignored: true, Reason: FailureGroupNotBound}, nil
	}
	receipt, err := application.repository.ReceiveEvent(ctx, EventReceipt{Provider: strings.TrimSpace(event.Provider), TenantID: strings.TrimSpace(event.TenantID), EventID: strings.TrimSpace(event.EventID), PayloadSHA256: event.Digest(), State: ReceiptReceived, ReceivedAt: now, UpdatedAt: now})
	if err != nil {
		return InboundResult{}, err
	}
	switch receipt.State {
	case ReceiptRejected:
		// A failed submission is the one rejection a retry may re-run; every
		// other rejection is final for this event.
		if receipt.FailureCode != FailureSubmitFailed {
			return InboundResult{Replayed: true, Rejected: true}, rejectionError(receipt.FailureCode)
		}
	case ReceiptIgnored:
		return InboundResult{Replayed: true, Ignored: true, Reason: receipt.FailureCode}, nil
	}
	lock := application.lockFor(locator)
	lock.Lock()
	defer lock.Unlock()
	route, err := application.routeDirect(ctx, event, locator, now)
	if err != nil {
		return InboundResult{Rejected: isRejection(err)}, err
	}
	return application.submit(ctx, event, route, now)
}

// routeDirect handles a personal one-to-one chat: the sender must be the
// binding's linked user and still hold Workspace access. The chat binding is
// read first because an existing thread does not say which binding created it.
func (application *Application) routeDirect(ctx context.Context, event InboundEvent, locator ThreadLocator, now time.Time) (inboundRoute, error) {
	actor, authErr := application.AuthorizeActor(ctx, event)
	binding, err := application.repository.GetThreadBinding(ctx, locator)
	newThread := errors.Is(err, ErrNotFound)
	if !newThread && err != nil {
		return inboundRoute{}, err
	}
	if authErr != nil {
		return inboundRoute{}, application.rejectDirect(ctx, event, authErr, now)
	}
	chat := actor.Binding
	if newThread {
		binding = ThreadBinding{Provider: chat.Provider, TenantID: chat.TenantID, ExternalChatID: chat.ExternalChatID, ExternalThreadID: event.ExternalThreadID, UserID: chat.UserID, WorkspaceID: chat.WorkspaceID, AgentBotID: chat.AgentBotID, CreatedAt: now, UpdatedAt: now}
	}
	if binding.UserID != actor.ExecutionUserID || binding.WorkspaceID != chat.WorkspaceID || binding.AgentBotID != actor.AgentBotID {
		return inboundRoute{}, application.reject(ctx, event, FailureThreadRebound, ErrThreadRebound, now)
	}
	return inboundRoute{binding: binding, newThread: newThread}, nil
}

// rejectDirect answers a direct message the chat binding does not authorize
// and records the rejection.
func (application *Application) rejectDirect(ctx context.Context, event InboundEvent, cause error, now time.Time) error {
	switch {
	case errors.Is(cause, ErrChatNotBound):
		if err := application.enqueueMessageReply(ctx, event, OutboxKindTurnRejected, "lark-direct-chat-not-bound:", replyTextDirectChatNotBound, now); err != nil {
			return err
		}
		return application.reject(ctx, event, FailureDirectChatNotBound, ErrChatNotBound, now)
	case errors.Is(cause, ErrChatNotAllowlisted):
		return application.rejectNotAllowlisted(ctx, event, now)
	case errors.Is(cause, ErrChatDisabled):
		return application.rejectChatDisabled(ctx, event, now)
	default:
		return application.rejectPrincipalForbidden(ctx, event, now)
	}
}

// chatAllowed asks the Workspace allowlist whether this chat may still be
// served. Missing or unavailable governance fails closed: inability to prove
// permission is not permission.
func (application *Application) chatAllowed(ctx context.Context, event InboundEvent, workspaceID string) bool {
	if application.allowlist == nil {
		return false
	}
	allowed, err := application.allowlist.ChatAllowed(ctx, event.Provider, event.TenantID, workspaceID, event.ExternalChatID)
	if err != nil {
		application.logger.Error("lark channel chat allowlist is unavailable", "provider", event.Provider, "tenant", event.TenantID, "chat", event.ExternalChatID, "error", err)
		return false
	}
	return allowed
}

// rejectChatDisabled answers the member once per message and records the
// rejection. The reply is keyed by the external message id, so a provider retry
// of the same message posts nothing more.
func (application *Application) rejectChatDisabled(ctx context.Context, event InboundEvent, now time.Time) error {
	if err := application.enqueueMessageReply(ctx, event, OutboxKindTurnRejected, "lark-chat-disabled:", replyTextChatDisabled, now); err != nil {
		return err
	}
	return application.reject(ctx, event, FailureChatDisabled, ErrChatDisabled, now)
}

// rejectPrincipalForbidden answers a sender whose platform identity does not
// authorize this chat, so a member whose link is missing learns what to do
// instead of writing into a silent chat.
func (application *Application) rejectPrincipalForbidden(ctx context.Context, event InboundEvent, now time.Time) error {
	if err := application.enqueueMessageReply(ctx, event, OutboxKindTurnRejected, "lark-principal-forbidden:", replyTextPrincipalForbidden, now); err != nil {
		return err
	}
	return application.reject(ctx, event, FailurePrincipalForbidden, ErrForbidden, now)
}

// rejectNotAllowlisted answers the member once per message and records the
// rejection. Removing a chat from the allowlist stops new Turns while the chat
// binding itself stays, so the operator can re-allow it without rebinding.
func (application *Application) rejectNotAllowlisted(ctx context.Context, event InboundEvent, now time.Time) error {
	if err := application.enqueueMessageReply(ctx, event, OutboxKindTurnRejected, "lark-chat-not-allowlisted:", replyTextChatNotAllowlisted, now); err != nil {
		return err
	}
	return application.reject(ctx, event, FailureChatNotAllowlisted, ErrChatNotAllowlisted, now)
}

// submit is the shared idempotent tail: message binding, Workspace Agent
// submission, thread binding persistence, receipt and the ack outbox. A
// submission the port refuses for a non-rejection reason is recorded as
// submit_failed on the receipt and message binding, answered with turn.failed
// and reported as nil to the transport (the SDK discards errors anyway); the
// error itself is logged.
func (application *Application) submit(ctx context.Context, event InboundEvent, route inboundRoute, now time.Time) (InboundResult, error) {
	binding, newThread := route.binding, route.newThread
	message, err := application.repository.BeginMessage(ctx, MessageBinding{Provider: event.Provider, TenantID: event.TenantID, ExternalMessageID: event.ExternalMessageID, EventID: event.EventID, ExternalChatID: event.ExternalChatID, ExternalThreadID: event.ExternalThreadID, SenderExternalID: event.SenderExternalID, UserID: binding.UserID, WorkspaceID: binding.WorkspaceID, AgentBotID: binding.AgentBotID, ConversationID: binding.ConversationID, SubmitKey: "lark:" + event.Provider + ":" + event.TenantID + ":" + event.ExternalMessageID, State: MessagePending, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		return InboundResult{}, err
	}
	if message.State == MessageSubmitted {
		if err = application.repository.SetReceiptState(ctx, event.Provider, event.TenantID, event.EventID, ReceiptSubmitted, "", now); err != nil {
			return InboundResult{}, err
		}
		return InboundResult{ConversationID: message.ConversationID, TurnID: message.TurnID, Replayed: true}, nil
	}
	accepted, err := application.submitter.SubmitWorkspaceAgentTurn(ctx, WorkspaceAgentSubmission{Origin: SubmissionOriginDirect, UserID: message.UserID, WorkspaceID: message.WorkspaceID, AgentBotID: message.AgentBotID, ConversationID: message.ConversationID, Text: event.Text, IdempotencyKey: message.SubmitKey, Provider: event.Provider, ExternalChatID: event.ExternalChatID})
	if err == nil && (strings.TrimSpace(accepted.ConversationID) == "" || strings.TrimSpace(accepted.TurnID) == "" || (!newThread && accepted.ConversationID != binding.ConversationID)) {
		err = ErrInvalid
	}
	if err != nil {
		if isRejection(err) {
			return InboundResult{Rejected: true}, err
		}
		return application.failSubmission(ctx, event, message, err, now)
	}
	if newThread {
		binding.ConversationID = accepted.ConversationID
		if err = application.repository.PutThreadBinding(ctx, binding); err != nil {
			return InboundResult{}, err
		}
	}
	message, err = application.repository.CompleteMessage(ctx, message.Provider, message.TenantID, message.ExternalMessageID, accepted.ConversationID, accepted.TurnID, now)
	if err != nil {
		return InboundResult{}, err
	}
	if err = application.repository.SetReceiptState(ctx, event.Provider, event.TenantID, event.EventID, ReceiptSubmitted, "", now); err != nil {
		return InboundResult{}, err
	}
	payload, _ := json.Marshal(outboxPayload{Provider: event.Provider, TenantID: event.TenantID, ExternalChatID: event.ExternalChatID, ExternalThreadID: event.ExternalThreadID, ExternalMessageID: event.ExternalMessageID, ConversationID: message.ConversationID, TurnID: message.TurnID})
	dedupe := "lark-accepted:" + event.Provider + ":" + event.TenantID + ":" + event.ExternalMessageID
	_, err = application.repository.EnqueueOutbox(ctx, Outbox{ID: dedupe, DedupeKey: dedupe, Kind: OutboxKindTurnAccepted, Payload: payload, State: OutboxQueued, AvailableAt: now, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		return InboundResult{}, err
	}
	return InboundResult{ConversationID: message.ConversationID, TurnID: message.TurnID}, nil
}

// failSubmission records a refused submission so it is visible to operators
// (receipt and message binding) and to the member (turn.failed reply). The
// reply is deduplicated per message, so a retry that fails again is silent.
func (application *Application) failSubmission(ctx context.Context, event InboundEvent, message MessageBinding, cause error, now time.Time) (InboundResult, error) {
	application.logger.Error("lark channel submission failed", "provider", event.Provider, "tenant", event.TenantID, "chat", event.ExternalChatID, "message", event.ExternalMessageID, "error", cause)
	if err := application.repository.FailMessage(ctx, message.Provider, message.TenantID, message.ExternalMessageID, now); err != nil {
		return InboundResult{}, err
	}
	if err := application.repository.SetReceiptState(ctx, event.Provider, event.TenantID, event.EventID, ReceiptRejected, FailureSubmitFailed, now); err != nil {
		return InboundResult{}, err
	}
	if err := application.enqueueMessageReply(ctx, event, OutboxKindTurnFailed, "lark-submit-failed:", replyTextSubmitFailed, now); err != nil {
		return InboundResult{}, err
	}
	return InboundResult{Rejected: true, Reason: FailureSubmitFailed}, nil
}

// enqueueMessageReply answers one inbound message that produced no Turn. The
// payload carries the message id so the adapter replies to it directly.
func (application *Application) enqueueMessageReply(ctx context.Context, event InboundEvent, kind, dedupePrefix, text string, now time.Time) error {
	payload, _ := json.Marshal(outboxPayload{Provider: event.Provider, TenantID: event.TenantID, ExternalChatID: event.ExternalChatID, ExternalThreadID: event.ExternalThreadID, ExternalMessageID: event.ExternalMessageID, Text: text})
	dedupe := dedupePrefix + event.Provider + ":" + event.TenantID + ":" + event.ExternalMessageID
	_, err := application.repository.EnqueueOutbox(ctx, Outbox{ID: dedupe, DedupeKey: dedupe, Kind: kind, Payload: payload, State: OutboxQueued, AvailableAt: now, CreatedAt: now, UpdatedAt: now})
	return err
}

func (application *Application) reject(ctx context.Context, event InboundEvent, code string, err error, now time.Time) error {
	_ = application.repository.SetReceiptState(ctx, event.Provider, event.TenantID, event.EventID, ReceiptRejected, code, now)
	return err
}

// lockFor serializes the first submissions of one provider thread. The durable
// idempotency records remain authoritative across restarts; the bounded shard
// locks prevent concurrent SDK callbacks in this process from creating two
// conversations before the first ThreadBinding has been persisted.
func (application *Application) lockFor(locator ThreadLocator) *sync.Mutex {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(locator.Provider + "\x00" + locator.TenantID + "\x00" + locator.ExternalChatID + "\x00" + locator.ExternalThreadID))
	return &application.threadLock[hash.Sum32()%uint32(len(application.threadLock))]
}

func rejectionError(code string) error {
	switch code {
	case FailureGroupChatClosed:
		return ErrGroupChatClosed
	case FailureGroupNotBound:
		return ErrGroupNotBound
	case FailureDirectChatNotBound:
		return ErrChatNotBound
	case FailureChatDisabled:
		return ErrChatDisabled
	case FailureThreadRebound:
		return ErrThreadRebound
	case FailureChatNotAllowlisted:
		return ErrChatNotAllowlisted
	}
	return ErrForbidden
}

func isRejection(err error) bool {
	return errors.Is(err, ErrForbidden) || errors.Is(err, ErrChatNotBound) || errors.Is(err, ErrGroupChatClosed) || errors.Is(err, ErrGroupNotBound) || errors.Is(err, ErrChatDisabled) || errors.Is(err, ErrThreadRebound) ||
		errors.Is(err, ErrChatNotAllowlisted)
}

// SetFlowOriginAuthorizer 由启动装配安装可信 Run 来源的即时授权；未安装时拒绝来源投递。
func (a *Application) SetFlowOriginAuthorizer(authorize func(context.Context, outboxPayload) error) {
	a.flowOriginAuthorizer = authorize
}
