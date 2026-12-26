package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	grouphttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/groupchat"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/pollbackoff"
)

type groupChatIMIdentity interface {
	ResolveLinkedPrincipal(context.Context, iam.ExternalIdentityReference) (iam.Principal, error)
	ResolveActivePrincipal(context.Context, string) (iam.Principal, error)
}
type groupChatIMRoots interface {
	EnsureRoot(context.Context, iam.Principal) (employee.Instance, error)
}
type groupChatIMThreadPolicies interface {
	LoadPolicy(context.Context, string, string) (botchannel.Policy, error)
}

// groupChatIM 统一记录群消息；只有显式 @ 才以已关联真人自己的 Root 进入共享上下文执行屏障。
type groupChatIM struct {
	materialConfig      func(context.Context, groups.Invocation) (larkChannelBootstrap, error)
	deliveryAuthority   func(context.Context, iam.Principal, groups.Delivery) error
	rejectDeniedMention bool
	installationID      string
	groups              *groups.Service
	identity            groupChatIMIdentity
	allowlist           conversation.ChatAllowlist
	roots               groupChatIMRoots
	execution           grouphttp.ExecutionPort
	progress            *groupChatProgress
	progressAuthority   groupInvocationAuthority
	threadPolicies      groupChatIMThreadPolicies
	botNames            *larkBotNameResolver
}

func newGroupChatIM(service *groups.Service, identity groupChatIMIdentity, allowlist conversation.ChatAllowlist) *groupChatIM {
	return &groupChatIM{groups: service, identity: identity, allowlist: allowlist}
}

// SetExecution 只在启动装配：群 @ 永远调用已关联触发者本人的 Root 和统一上下文屏障。
func (b *groupChatIM) SetExecution(roots groupChatIMRoots, execution grouphttp.ExecutionPort) error {
	if b == nil || roots == nil || execution == nil || b.roots != nil || b.execution != nil {
		return groups.ErrInvalid
	}
	b.roots, b.execution = roots, execution
	if x, ok := execution.(groupChatExecution); ok {
		if store, ok := x.receipts.(postgresGroupExecutions); ok && store.bodies != nil {
			b.progress = &groupChatProgress{store: store, employees: x.employees}
		}
	}
	return nil
}

// groupChatInstallation 冻结真实 App/组织/租户安装命名空间，不能用裸 tenant/chat 合并不同 Bot。
func groupChatInstallation(c larkChannelBootstrap) string {
	raw, _ := json.Marshal([]string{c.Provider, c.OrganizationID, c.TenantID, c.AppID})
	return "installation:" + gc.Digest(raw)
}

var errGroupUnlinkedMention = errors.New("groupchat.initiator_binding_required")

func (b *groupChatIM) observe(ctx context.Context, c larkChannelBootstrap, event conversation.InboundEvent) error {
	if b == nil || b.groups == nil || b.identity == nil || b.allowlist == nil {
		return groups.ErrInvalid
	}
	if event.ChatType != conversation.ChatTypeGroup || event.Provider != c.Provider || event.TenantID != c.TenantID || event.SenderExternalID == "" {
		return nil
	}
	if imgateway.SupportsGroupCollection(c.Provider) {
		collected, err := b.collect(ctx, c, event)
		if err != nil || !collected {
			return err
		}
		if !event.MentionedBot || event.UnsupportedContent {
			return nil
		}
	}
	if event.UnsupportedContent {
		return nil
	}
	p, err := b.identity.ResolveLinkedPrincipal(ctx, iam.ExternalIdentityReference{OrganizationID: c.OrganizationID, ConnectionID: c.ConnectionID, Provider: c.Provider, ExternalTenantID: c.TenantID, Issuer: c.Issuer, Subject: event.SenderExternalID})
	if errors.Is(err, iam.ErrNotFound) || errors.Is(err, iam.ErrForbidden) {
		if event.MentionedBot && imgateway.SupportsGroupCollection(c.Provider) {
			return errGroupUnlinkedMention
		}
		return nil
	}
	if err != nil {
		return err
	}
	if p.IsService() || p.Status != iam.UserActive {
		return nil
	}
	return b.observePrincipal(ctx, c, event, p, func(ctx context.Context, p iam.Principal, _ groups.Group) (string, error) {
		if b.roots == nil || b.execution == nil {
			return "", groups.ErrWaitingContext
		}
		root, err := b.roots.EnsureRoot(ctx, p)
		if err != nil {
			return "", err
		}
		if root.EmployeeID == "" || root.OwnerUserID != p.SubjectID || root.Kind != employee.Root || root.Lifecycle != employee.Active {
			return "", groups.ErrForbidden
		}
		return root.EmployeeID, nil
	})
}
func (b *groupChatIM) installation(c larkChannelBootstrap) string {
	if b.installationID != "" {
		return b.installationID
	}
	return groupChatInstallation(c)
}

// observePrincipal 只接收可信入口已恢复的真人；具体 Bot 决定目标员工，群日志和屏障保持统一。
func (b *groupChatIM) observePrincipal(ctx context.Context, c larkChannelBootstrap, event conversation.InboundEvent, p iam.Principal, target func(context.Context, iam.Principal, groups.Group) (string, error), sources ...groups.InvocationSource) error {
	if b == nil || b.groups == nil || b.identity == nil || b.allowlist == nil {
		return groups.ErrInvalid
	}
	if p.SubjectID == "" || p.IsService() || p.Status != iam.UserActive {
		return groups.ErrForbidden
	}
	channel := groups.Channel{NamespaceID: groups.ChannelNamespace(c.Provider, c.OrganizationID, c.TenantID), Provider: c.Provider, InstallationID: b.installation(c), ExternalGroupID: event.ExternalChatID, ChatName: event.ExternalChatName}
	groupID, _, err := b.groups.ResolveChannel(ctx, channel)
	var group groups.Group
	if err == nil {
		group, err = b.groups.Get(ctx, p, groupID)
	}
	if errors.Is(err, groups.ErrNotFound) || errors.Is(err, groups.ErrForbidden) || !group.Membership.Write {
		workspace, e := b.verifiedWorkspace(ctx, c, p, event.ExternalChatID)
		if e != nil {
			return e
		}
		if workspace == "" {
			return b.deniedMention(event)
		}
		group, err = b.groups.EnsureVerifiedChannel(ctx, p, channel, workspace)
	}
	if errors.Is(err, groups.ErrForbidden) {
		return b.deniedMention(event)
	}
	if err != nil {
		return err
	}
	allowed, err := b.allowlist.ChatAllowed(ctx, c.Provider, c.TenantID, group.Membership.WorkspaceID, event.ExternalChatID)
	if err != nil {
		return err
	}
	if !allowed {
		return b.deniedMention(event)
	}
	frozen, replayed, err := b.groups.FrozenInvocationSource(ctx, p, channel, event.ExternalMessageID)
	if err != nil {
		return err
	}
	if replayed {
		event.ReplyInThread = frozen.ReplyInThread
	} else if b.threadPolicies != nil && event.MentionedBot && (imgateway.IsLarkProvider(c.Provider) || c.Provider == "slack") {
		policy, err := b.threadPolicies.LoadPolicy(ctx, c.Provider, c.TenantID)
		if err != nil {
			return err
		}
		// 沿用平台 Bot 显式全局指令；在入站时冻结，后续开关不改投在途输出。
		event.ReplyInThread = event.ReplyInThread || policy.Threaded
	}
	thread := event.ExternalThreadID
	if thread == event.ExternalMessageID && !event.ReplyInThread {
		thread = ""
	}
	rootID := ""
	var targetErr error
	if event.MentionedBot {
		rootID, targetErr = target(ctx, p, group)
	}
	var invocation *groups.InvocationSource
	if rootID != "" {
		source := groups.InvocationSource{Provider: c.Provider, InstallationID: b.installation(c), TenantID: c.TenantID, OrganizationID: c.OrganizationID, AppID: c.AppID, Issuer: c.Issuer, ConnectionID: c.ConnectionID, ExternalGroupID: event.ExternalChatID, ExternalMessageID: event.ExternalMessageID, ExternalThreadID: event.ExternalThreadID, SenderID: event.SenderExternalID}
		if len(sources) > 0 {
			source = sources[0]
		}
		if replayed {
			source = frozen
		}
		source.ReplyInThread = event.ReplyInThread && thread == event.ExternalMessageID
		invocation = &source
		if err := recheckGroupExecutionAuthority(ctx, group.Membership.WorkspaceID); err != nil {
			return err
		}
	}
	sharedText := event.RawText
	if sharedText == "" {
		sharedText = event.Text
	}
	request := groups.IngressRequest{Channel: channel, ExternalMessageID: event.ExternalMessageID, ExternalThreadID: thread, Text: sharedText, TargetActorID: rootID, Invocation: invocation}
	if imgateway.SupportsGroupCollection(c.Provider) {
		if rootID == "" {
			return targetErr
		}
		author := groupExternalAuthor(c, event)
		request.ExternalAuthor = &author
	}
	sent, err := b.groups.Ingress(ctx, p, request)
	if err != nil {
		return err
	}
	if targetErr != nil {
		return targetErr
	}
	if rootID == "" {
		return nil
	}
	if b.execution == nil {
		return groups.ErrWaitingContext
	}
	// 回流的 Bot 答复没有此真人/目标身份，不能被供应商重复事件当成执行命令。
	if (sent.Event.SenderID != p.SubjectID && sent.Event.ExternalAuthor == nil) || sent.Event.ActorID != "" {
		return groups.ErrForbidden
	}
	// 共享消息和 invocation 引用已在同一事务提交；供应商回调不等待个人 Sandbox。
	return nil
}

func (b *groupChatIM) deniedMention(event conversation.InboundEvent) error {
	if b.rejectDeniedMention && event.MentionedBot {
		return groups.ErrForbidden
	}
	return nil
}

// groupChatReplyStore 将 SDK 检查点分流到共享消息 outbox；正文不进入 PG，旧 Bot 投递保持原路径。
type groupChatReplyStore struct {
	original  imgateway.ReplyDeliveryStore
	autopilot imgateway.ReplyDeliveryStore
	groups    *groups.Service
	progress  *groupChatProgress
}

func (s groupChatReplyStore) SaveReplyDelivery(ctx context.Context, reply imgateway.Reply, raw json.RawMessage) error {
	if strings.HasPrefix(reply.ID, "reply_") && s.autopilot != nil {
		return s.autopilot.SaveReplyDelivery(ctx, reply, raw)
	}
	if strings.HasPrefix(reply.ID, "group-progress:") {
		if s.progress == nil {
			return groups.ErrInvalid
		}
		return s.progress.saveCheckpoint(ctx, reply, raw)
	}
	if !strings.HasPrefix(reply.ID, "groupchat:") {
		return s.original.SaveReplyDelivery(ctx, reply, raw)
	}
	fields := strings.Split(reply.ID, ":")
	if len(fields) != 4 {
		return groups.ErrInvalid
	}
	seq, err := strconv.ParseInt(fields[3], 10, 64)
	if err != nil {
		return groups.ErrInvalid
	}
	return s.groups.SaveDeliveryReceipt(ctx, fields[1], seq, reply.LeaseToken, raw, reply.ExternalMessageID, reply.DeliveryReceiptID, fields[2])
}

// runDelivery 使用受管理 session 的生命周期；unknown 只展示并等待外部回执，不盲重发。
func (b *groupChatIM) runDelivery(ctx context.Context, c larkChannelBootstrap, sender imgateway.ReplySender) {
	run, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); b.runInvocations(run, c, nil, b.platformInvocationAuthority(c), nil) }()
	defer func() { cancel(); <-done }()
	backoff := pollbackoff.NewIdle(time.Second)
	for {
		worked, err := b.deliverPendingPass(ctx, c, sender)
		if err != nil && ctx.Err() == nil {
			slog.Warn("group chat delivery pending", "provider", c.Provider)
		}
		if worked {
			backoff.Reset()
		}
		if _, stopped := backoff.Wait(ctx, nil); stopped {
			return
		}
	}
}
func (b *groupChatIM) deliverPending(ctx context.Context, c larkChannelBootstrap, sender imgateway.ReplySender) error {
	_, err := b.deliverPendingPass(ctx, c, sender)
	return err
}
func (b *groupChatIM) deliverPendingPass(ctx context.Context, c larkChannelBootstrap, sender imgateway.ReplySender) (bool, error) {
	var joined error
	if b.progress != nil && (imgateway.IsLarkProvider(c.Provider) || c.Provider == "slack") {
		joined = b.deliverProgress(ctx, c, sender)
	}
	deliveries, err := b.groups.OutboxForInstallation(ctx, c.Provider, b.installation(c), 100)
	if err != nil {
		return false, err
	}
	for _, delivery := range deliveries {
		if delivery.State != "pending" || delivery.Channel.Provider != c.Provider || delivery.Channel.InstallationID != b.installation(c) {
			continue
		}
		joined = errors.Join(joined, b.deliverOneOutbox(ctx, c, sender, delivery))
	}
	return len(deliveries) > 0, joined
}

func (b *groupChatIM) deliverOneOutbox(ctx context.Context, c larkChannelBootstrap, sender imgateway.ReplySender, delivery groups.Delivery) error {
	if e := b.groups.MarkDeliveryAttempt(ctx, delivery.GroupChatID, delivery.TopicID, delivery.Seq); e != nil {
		return e
	}
	p, group, ok, err := b.authorizeDeliveryPrincipal(ctx, c, delivery)
	if !ok || err != nil {
		return err
	}
	if b.deliveryAuthority != nil {
		if e := b.deliveryAuthority(iam.WithPrincipal(ctx, p), p, delivery); e != nil {
			return e
		}
	}
	return b.claimAndSendOutbox(ctx, c, sender, p, group, delivery)
}

func (b *groupChatIM) claimAndSendOutbox(ctx context.Context, c larkChannelBootstrap, sender imgateway.ReplySender, p iam.Principal, group groups.Group, delivery groups.Delivery) error {
	progressID, progressCheckpoint, ready, progressErr := b.finalGroupProgress(ctx, delivery)
	if progressErr != nil || !ready {
		return progressErr
	}
	claimed, e := b.groups.ClaimDelivery(ctx, p, delivery.GroupChatID, delivery.Seq, delivery.TopicID)
	if errors.Is(e, groups.ErrConflict) {
		return nil
	}
	if e != nil {
		return e
	}
	reply := b.buildGroupReply(ctx, p, c, group.Membership.WorkspaceID, group.ID, claimed, progressID, progressCheckpoint)
	// Claim 在网络副作用之前持久化 unknown；即使发送成功但回执丢失也不会重复生成一条逻辑消息。
	if e = sender.SendBotReply(ctx, reply); e != nil {
		return fmt.Errorf("group delivery outcome unknown: %w", e)
	}
	return b.groups.CompleteDelivery(ctx, claimed.GroupChatID, claimed.Seq, claimed.Token, claimed.TopicID)
}

func (b *groupChatIM) authorizeDeliveryPrincipal(ctx context.Context, c larkChannelBootstrap, delivery groups.Delivery) (iam.Principal, groups.Group, bool, error) {
	p, ok, err := b.resolveDeliverySender(ctx, delivery)
	if !ok || err != nil {
		return iam.Principal{}, groups.Group{}, false, err
	}
	group, ok, err := b.resolveDeliveryGroup(ctx, c, p, delivery)
	if !ok || err != nil {
		return iam.Principal{}, groups.Group{}, false, err
	}
	return p, group, true, nil
}

func (b *groupChatIM) resolveDeliverySender(ctx context.Context, delivery groups.Delivery) (iam.Principal, bool, error) {
	p, e := b.identity.ResolveActivePrincipal(ctx, delivery.Event.SenderID)
	if errors.Is(e, iam.ErrForbidden) || errors.Is(e, iam.ErrNotFound) || (e == nil && (p.SubjectID != delivery.Event.SenderID || p.Status != iam.UserActive || p.IsService())) {
		return iam.Principal{}, false, b.groups.RecordDelivery(ctx, delivery.GroupChatID, delivery.Seq, "failed", "", delivery.TopicID)
	}
	if e != nil {
		return iam.Principal{}, false, e
	}
	return p, true, nil
}

func (b *groupChatIM) resolveDeliveryGroup(ctx context.Context, c larkChannelBootstrap, p iam.Principal, delivery groups.Delivery) (groups.Group, bool, error) {
	group, e := b.groups.Get(ctx, p, delivery.GroupChatID)
	if errors.Is(e, groups.ErrForbidden) || errors.Is(e, groups.ErrNotFound) {
		return groups.Group{}, false, b.groups.RecordDelivery(ctx, delivery.GroupChatID, delivery.Seq, "failed", "", delivery.TopicID)
	}
	if e != nil {
		return groups.Group{}, false, e
	}
	allowed, e := b.allowlist.ChatAllowed(ctx, c.Provider, c.TenantID, group.Membership.WorkspaceID, delivery.Channel.ExternalGroupID)
	if e != nil {
		return groups.Group{}, false, e
	}
	if !allowed {
		return groups.Group{}, false, b.groups.RecordDelivery(ctx, delivery.GroupChatID, delivery.Seq, "failed", "", delivery.TopicID)
	}
	return group, true, nil
}

func (b *groupChatIM) buildGroupReply(ctx context.Context, p iam.Principal, c larkChannelBootstrap, workspaceID, groupID string, claimed groups.ClaimedDelivery, progressID string, progressCheckpoint []byte) imgateway.Reply {
	text := claimed.Event.Text
	if claimed.Event.Deleted {
		text = "[消息已删除]"
	}
	reply := imgateway.Reply{ID: claimed.DeliveryID, Provider: c.Provider, TenantID: c.TenantID, ChatID: claimed.Channel.ExternalGroupID, ChatType: imgateway.ChatTypeGroup, Text: text, Revision: claimed.Event.Revision, LeaseToken: claimed.Token, Delivery: claimed.Checkpoint, Threaded: claimed.ExternalThreadID != "", ReplyTo: claimed.ExternalThreadID}
	// 使用可修订卡片保留原供应商 messageId；长正文仍以共享服务原文为准。
	if visible := []rune(text); len(visible) > 5000 {
		text = string(visible[:5000]) + "\n\n[长消息已截取，请在 SkyMythos 群聊查看完整原文]"
	}
	title := b.replyCardTitle(ctx, p, c, workspaceID, groupID, claimed.Event.ActorID)
	if len(progressCheckpoint) > 0 && len(reply.Delivery) == 0 {
		reply.ProgressReplyID = progressID
		reply.Delivery = progressCheckpoint
	}
	if !imgateway.IsLarkProvider(c.Provider) {
		reply.Text = title + "\n" + text
		return reply
	}
	reply.Interaction = &imgateway.InteractionView{Title: title, Result: text}
	return reply
}

// verifiedWorkspace 只在唯一受权 Workspace 时自动建立群成员；歧义不猜选、不借 Bot owner。
func (b *groupChatIM) verifiedWorkspace(ctx context.Context, c larkChannelBootstrap, p iam.Principal, chatID string) (string, error) {
	candidates := map[string]bool{}
	for _, id := range p.WorkspaceIDs {
		candidates[id] = true
	}
	for _, m := range p.Memberships {
		candidates[m.WorkspaceID] = true
	}
	selected := ""
	for id := range candidates {
		allowed, e := b.allowlist.ChatAllowed(ctx, c.Provider, c.TenantID, id, chatID)
		if e != nil {
			return "", e
		}
		if !allowed {
			continue
		}
		if selected != "" {
			return "", nil
		}
		selected = id
	}
	return selected, nil
}

func (b *groupChatIM) replyCardTitle(ctx context.Context, p iam.Principal, c larkChannelBootstrap, workspaceID, groupID, actorID string) string {
	if actorID == "" {
		if p.DisplayName != "" {
			return p.DisplayName
		}
		return "群成员"
	}
	if b.progress == nil {
		return "AI 助手"
	}
	author, err := b.progress.employees.Get(ctx, p, actorID, employee.ExecutionScope{WorkspaceID: workspaceID, AudienceKind: "group", AudienceID: groupID})
	if err != nil || author.DisplayName == "" {
		return "AI 助手"
	}
	if author.Kind == employee.Root {
		if botName := b.botNames.Resolve(ctx, c); botName != "" {
			return botName
		}
	}
	return author.DisplayName
}
