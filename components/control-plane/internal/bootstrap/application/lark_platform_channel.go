package application

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/chatbridge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type larkPlatformChannel struct {
	groupChats            *groupChatIM
	consoleBase           func(context.Context) (string, error)
	interactions          *chatbridge.LarkInteractionBridge
	store                 botchannel.Store
	botNames              *larkBotNameResolver
	backend               func(larkChannelBootstrap) (botchannel.Backend, error)
	onGroupMentionClaim   func(context.Context, larkChannelBootstrap, conversation.InboundEvent) bool
	onGroupScheduleReply  func(context.Context, larkChannelBootstrap, conversation.InboundEvent, botchannel.Route) (bool, error)
	onBotRemoved          func(context.Context, larkChannelBootstrap, imgateway.GroupLifecycleEvent) error
	onMessageRecalled     func(context.Context, larkChannelBootstrap, imgateway.MessageLifecycleEvent) error
	onGroupManagedInbound func(context.Context, larkChannelBootstrap, imgateway.ReplySender, conversation.InboundEvent) (bool, error)
	autopilotReplies      imgateway.ReplyDeliveryStore
	activeSender          atomic.Pointer[imgateway.ReplySender]
	slackWebhook          *chatbridge.SlackPlatformWebhookBridge
	agentRuns             *larkAgentRunBridge
}

func (channel *larkPlatformChannel) loadActiveSender() imgateway.ReplySender {
	if channel == nil {
		return nil
	}
	if ptr := channel.activeSender.Load(); ptr != nil {
		return *ptr
	}
	return nil
}

func (channel *larkPlatformChannel) hook(bootstraps ...larkChannelBootstrap) func(context.Context, conversation.InboundEvent) (conversation.InboundEvent, bool, error) {
	return func(ctx context.Context, in conversation.InboundEvent) (out conversation.InboundEvent, handled bool, err error) {
		defer func() {
			if errors.Is(err, groups.ErrDissolved) || botchannel.IsGroupDissolved(err) {
				out, handled, err = in, true, nil
			}
		}()
		return channel.dispatchHookInbound(ctx, bootstraps, in)
	}
}

func (channel *larkPlatformChannel) dispatchHookInbound(ctx context.Context, bootstraps []larkChannelBootstrap, in conversation.InboundEvent) (conversation.InboundEvent, bool, error) {
	event := platformBotEvent(in)
	stampPlatformBotConnector(bootstraps, in, &event)
	if in.ChatType == conversation.ChatTypeGroup {
		if done, err := channel.dispatchGroupInbound(ctx, bootstraps, &in, &event); done || err != nil {
			return in, true, err
		}
	}
	if channel.groupChats != nil && len(bootstraps) == 1 {
		return channel.observeOrEnqueueSharedInbound(ctx, bootstraps[0], in, event)
	}
	if !event.Group {
		return in, true, channel.store.Enqueue(ctx, event)
	}
	return channel.enqueueLegacyGroupInbound(ctx, in, event)
}

func stampPlatformBotConnector(bootstraps []larkChannelBootstrap, in conversation.InboundEvent, event *botchannel.Event) {
	if len(bootstraps) != 1 {
		return
	}
	input, _ := botchannel.Parse(in.Text)
	if input.Command == "automation" || (input.Command == "" && (in.ChatType != conversation.ChatTypeGroup || in.MentionedBot)) {
		c := bootstraps[0]
		event.PlatformBotID = automation.PlatformBotConnectorID(c.OrganizationID, c.Provider, c.TenantID, c.AppID, c.Domain)
	}
}

func (channel *larkPlatformChannel) dispatchGroupInbound(ctx context.Context, bootstraps []larkChannelBootstrap, in *conversation.InboundEvent, event *botchannel.Event) (bool, error) {
	if in.MentionedBot {
		if done, err := channel.handleGroupMentionedInbound(ctx, bootstraps, in, event); done || err != nil {
			return true, err
		}
	}
	if channel.groupChats != nil && len(bootstraps) == 1 {
		if done, err := channel.handleGroupThreadContinuation(ctx, bootstraps[0], in, event); done || err != nil {
			return true, err
		}
	}
	if len(bootstraps) == 1 && channel.onGroupManagedInbound != nil && !isPlatformControlCommand(in.Text) {
		if channel.groupChats != nil {
			collected, cErr := channel.groupChats.collect(ctx, bootstraps[0], *in)
			if cErr != nil || !collected {
				return true, cErr
			}
		}
		if handled, err := channel.onGroupManagedInbound(ctx, bootstraps[0], channel.loadActiveSender(), *in); handled || err != nil {
			return true, err
		}
	}
	return false, nil
}

func isPlatformControlCommand(text string) bool {
	input, _ := botchannel.Parse(text)
	switch input.Command {
	case "automation", "automations", "status", "result", "topic", "group-admin":
		return true
	default:
		return false
	}
}

func (channel *larkPlatformChannel) handleGroupMentionedInbound(ctx context.Context, bootstraps []larkChannelBootstrap, in *conversation.InboundEvent, event *botchannel.Event) (bool, error) {
	if len(bootstraps) == 1 && channel.onGroupMentionClaim != nil && channel.onGroupMentionClaim(ctx, bootstraps[0], *in) {
		return true, nil
	}
	if len(bootstraps) == 1 && channel.onGroupScheduleReply != nil {
		if done, err := channel.tryHandleGroupScheduleThread(ctx, bootstraps[0], in, event.ThreadID); done || err != nil {
			return true, err
		}
	}
	return channel.enqueueGroupMentionCommand(ctx, bootstraps, in, event)
}

func (channel *larkPlatformChannel) enqueueGroupMentionCommand(ctx context.Context, bootstraps []larkChannelBootstrap, in *conversation.InboundEvent, event *botchannel.Event) (bool, error) {
	input, _ := botchannel.Parse(in.Text)
	if input.Command == "" && len(bootstraps) == 1 && channel.groupChats != nil {
		collected, err := channel.groupChats.collect(ctx, bootstraps[0], *in)
		if err != nil || !collected {
			return true, err
		}
		if channel.onGroupManagedInbound != nil {
			if handled, mErr := channel.onGroupManagedInbound(ctx, bootstraps[0], channel.loadActiveSender(), *in); handled || mErr != nil {
				return true, mErr
			}
		}
		event.Source = in
		return true, channel.store.Enqueue(ctx, *event)
	}
	if input.Command == "" && len(bootstraps) == 1 && channel.onGroupManagedInbound != nil {
		if handled, err := channel.onGroupManagedInbound(ctx, bootstraps[0], channel.loadActiveSender(), *in); handled || err != nil {
			return true, err
		}
	}
	if done, err := channel.enqueueMentionAutomationIfMatched(ctx, bootstraps, *in, input.Command, event); done || err != nil {
		return true, err
	}
	if input.Command == "topic" || input.Command == "group-admin" {
		return true, channel.store.Enqueue(ctx, *event)
	}
	return false, nil
}

func (channel *larkPlatformChannel) enqueueMentionAutomationIfMatched(ctx context.Context, bootstraps []larkChannelBootstrap, in conversation.InboundEvent, cmd string, event *botchannel.Event) (bool, error) {
	isAuto, err := channel.matchGroupAutomationCommand(ctx, in, cmd, event)
	if err != nil || !isAuto {
		return false, err
	}
	if channel.groupChats != nil && len(bootstraps) == 1 {
		if cErr := channel.groupChats.collectAutomation(ctx, bootstraps[0], in); cErr != nil {
			return true, cErr
		}
	}
	return true, channel.store.Enqueue(ctx, *event)
}

func (channel *larkPlatformChannel) matchGroupAutomationCommand(ctx context.Context, in conversation.InboundEvent, cmd string, event *botchannel.Event) (bool, error) {
	if cmd == "automation" || cmd == "automations" {
		return true, nil
	}
	if cmd != "status" && cmd != "result" {
		return false, nil
	}
	_, matchedThread, ok, err := channel.lookupGroupThreadRoute(ctx, in, event.ThreadID)
	if err != nil || !ok {
		return false, err
	}
	event.ThreadID = matchedThread
	return true, nil
}

func (channel *larkPlatformChannel) tryHandleGroupScheduleThread(ctx context.Context, bootstrap larkChannelBootstrap, in *conversation.InboundEvent, primaryThreadID string) (bool, error) {
	route, matchedThread, ok, err := channel.lookupGroupThreadRoute(ctx, *in, primaryThreadID)
	if err != nil || !ok || route.Kind != "group_schedule" {
		return false, err
	}
	if channel.groupChats != nil {
		if _, cErr := channel.groupChats.collect(ctx, bootstrap, *in); cErr != nil {
			return true, cErr
		}
	}
	in.ExternalThreadID = matchedThread
	handledBySchedule, sErr := channel.onGroupScheduleReply(ctx, bootstrap, *in, route)
	return handledBySchedule || sErr != nil, sErr
}

func (channel *larkPlatformChannel) handleGroupThreadContinuation(ctx context.Context, bootstrap larkChannelBootstrap, in *conversation.InboundEvent, event *botchannel.Event) (bool, error) {
	route, matchedThread, ok, err := channel.lookupGroupThreadRoute(ctx, *in, event.ThreadID)
	if err != nil || !ok {
		return false, err
	}
	if route.Kind == "group_schedule" && channel.onGroupScheduleReply != nil {
		return channel.tryHandleGroupScheduleThread(ctx, bootstrap, in, event.ThreadID)
	}
	if route.Kind != "automation" {
		return false, nil
	}
	event.ThreadID = matchedThread
	if parsed, _ := botchannel.Parse(in.Text); parsed.Command == "automation" {
		if cErr := channel.groupChats.collectAutomation(ctx, bootstrap, *in); cErr != nil {
			return true, cErr
		}
		return true, channel.store.Enqueue(ctx, *event)
	}
	_, cErr := channel.groupChats.collect(ctx, bootstrap, *in)
	return true, cErr
}

func (channel *larkPlatformChannel) observeOrEnqueueSharedInbound(ctx context.Context, bootstrap larkChannelBootstrap, in conversation.InboundEvent, event botchannel.Event) (conversation.InboundEvent, bool, error) {
	if err := channel.groupChats.observe(ctx, bootstrap, in); err != nil {
		if errors.Is(err, errGroupUnlinkedMention) {
			return in, true, channel.store.Enqueue(ctx, event)
		}
		return in, true, err
	}
	if in.ChatType == conversation.ChatTypeGroup {
		return in, true, nil
	}
	return in, true, channel.store.Enqueue(ctx, event)
}

func (channel *larkPlatformChannel) enqueueLegacyGroupInbound(ctx context.Context, in conversation.InboundEvent, event botchannel.Event) (conversation.InboundEvent, bool, error) {
	if !in.MentionedBot {
		_, matchedThread, ok, err := channel.lookupGroupThreadRoute(ctx, in, event.ThreadID)
		if err != nil || !ok {
			return in, true, err
		}
		event.ThreadID = matchedThread
	} else if event.ThreadID == "" {
		if _, matchedThread, ok, err := channel.lookupGroupThreadRoute(ctx, in, ""); err == nil && ok {
			event.ThreadID = matchedThread
		}
	}
	return in, true, channel.store.Enqueue(ctx, event)
}

func (channel *larkPlatformChannel) lookupGroupThreadRoute(ctx context.Context, in conversation.InboundEvent, primaryThreadID string) (botchannel.Route, string, bool, error) {
	if channel == nil || channel.store == nil {
		return botchannel.Route{}, "", false, nil
	}
	var keys []string
	for _, k := range []string{primaryThreadID, in.RootMessageID, in.ParentMessageID} {
		if k != "" && k != in.ExternalMessageID && !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	for _, key := range keys {
		route, err := channel.store.LookupRoute(ctx, in.Provider, in.TenantID, in.ExternalChatID, key)
		if err == nil {
			return route, key, true, nil
		}
		if !errors.Is(err, botchannel.ErrNotFound) {
			return botchannel.Route{}, "", false, err
		}
	}
	return botchannel.Route{}, "", false, nil
}

func (channel *larkPlatformChannel) threaded(ctx context.Context, provider, tenant, chat, root string) (bool, error) {
	route, err := channel.store.LookupRoute(ctx, provider, tenant, chat, root)
	if errors.Is(err, botchannel.ErrNotFound) {
		return false, nil
	}
	return route.Threaded, err
}

func platformBotEvent(in conversation.InboundEvent) botchannel.Event {
	thread := in.ExternalThreadID
	if thread == in.ExternalMessageID {
		thread = ""
	}
	return botchannel.Event{Provider: in.Provider, TenantID: in.TenantID, ChatID: in.ExternalChatID, EventID: in.Provider + ":" + in.TenantID + ":" + in.EventID, MessageID: in.ExternalMessageID, ThreadID: thread, SenderID: in.SenderExternalID, Text: in.Text, Group: in.ChatType == conversation.ChatTypeGroup, UnsupportedContent: in.UnsupportedContent}
}

type larkPlatformGuard struct {
	botchannel.Backend
	sender imgateway.ReplySender
}

func (guard larkPlatformGuard) SendBotReply(ctx context.Context, reply botchannel.Reply) error {
	if id := reply.Event.PlatformBotID; id != "" {
		backend, ok := guard.Backend.(interface {
			CanDeliverAutomation(context.Context, string) (bool, error)
		})
		if !ok {
			return nil
		}
		active, err := backend.CanDeliverAutomation(ctx, id)
		if err != nil || !active {
			return err
		}
	}
	if reply.Session != nil {
		actor, err := guard.Resolve(ctx, reply.Event)
		if errors.Is(err, botchannel.ErrUnauthorized) || err == nil && actor.UserID != reply.Session.UserID {
			return nil
		}
		if err != nil {
			return err
		}
		if err := guard.CanDeliver(ctx, actor, *reply.Session); err != nil {
			if errors.Is(err, botchannel.ErrUnauthorized) {
				return nil
			}
			return err
		}
	}
	if err := guard.sender.SendBotReply(ctx, reply.GatewayReply()); err != nil {
		return err
	}
	if reply.Event.PlatformBotID != "" && !reply.Streaming {
		if sender, ok := guard.sender.(imgateway.AcknowledgementSender); ok {
			feedback := reply.GatewayReply()
			feedback.ReplyTo = reply.Event.MessageID
			return sender.Acknowledge(ctx, feedback)
		}
	}
	return nil
}

func (guard larkPlatformGuard) Acknowledge(ctx context.Context, reply botchannel.Reply) error {
	if reply.Session == nil {
		return imgateway.ErrForbidden
	}
	actor, err := guard.Resolve(ctx, reply.Event)
	if err != nil {
		return err
	}
	if actor.UserID != reply.Session.UserID {
		return imgateway.ErrForbidden
	}
	if err := guard.CanDeliver(ctx, actor, *reply.Session); err != nil {
		return err
	}
	if sender, ok := guard.sender.(imgateway.AcknowledgementSender); ok {
		return sender.Acknowledge(ctx, reply.GatewayReply())
	}
	return nil
}

func (guard larkPlatformGuard) ProjectConversation(ctx context.Context, actor botchannel.Actor, session botchannel.Session, execution *botchannel.Execution) (botchannel.ConversationViews, error) {
	backend, ok := guard.Backend.(botchannel.ConversationBackend)
	if !ok {
		return botchannel.ConversationViews{}, nil
	}
	return backend.ProjectConversation(ctx, actor, session, execution)
}

func (guard larkPlatformGuard) ProcessControl(ctx context.Context, actor botchannel.Actor, session botchannel.Session, input botchannel.ControlInput) (botchannel.Result, error) {
	backend, ok := guard.Backend.(botchannel.ConversationBackend)
	if !ok {
		return botchannel.Result{}, imgateway.ErrInvalid
	}
	return backend.ProcessControl(ctx, actor, session, input)
}

func (guard larkPlatformGuard) AdvanceOperation(ctx context.Context, actor botchannel.Actor, session botchannel.Session, operation botchannel.Execution) (botchannel.Result, error) {
	backend, ok := guard.Backend.(botchannel.OperationBackend)
	if !ok {
		return botchannel.Result{}, errors.New("platform Bot backend cannot advance operations")
	}
	return backend.AdvanceOperation(ctx, actor, session, operation)
}

func (guard larkPlatformGuard) AbandonOperation(session botchannel.Session, operation botchannel.Execution) botchannel.Result {
	backend, ok := guard.Backend.(botchannel.OperationBackend)
	if !ok {
		return botchannel.Result{Session: session}
	}
	return backend.AbandonOperation(session, operation)
}

func (guard larkPlatformGuard) ExpireOperation(session botchannel.Session, operation botchannel.Execution) (botchannel.Result, bool) {
	backend, ok := guard.Backend.(botchannel.OperationBackend)
	if !ok {
		return botchannel.Result{}, false
	}
	return backend.ExpireOperation(session, operation)
}

func (guard larkPlatformGuard) AdvanceOperationProgress(ctx context.Context, actor botchannel.Actor, session botchannel.Session, operation botchannel.Execution, input botchannel.Input) (botchannel.Result, error) {
	backend, ok := guard.Backend.(botchannel.OperationProgressBackend)
	if !ok {
		return guard.AdvanceOperation(ctx, actor, session, operation)
	}
	return backend.AdvanceOperationProgress(ctx, actor, session, operation, input)
}
