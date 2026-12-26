package application

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupmaterials"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	grouphttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/groupchat"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/pollbackoff"
)

var errGroupInvocationContextChanged = errors.New("groupchat.invocation_context_changed")

const groupInvocationBudget = 90 * time.Second
const groupInvocationLease = 2 * time.Minute

type groupInvocationExecution interface {
	grouphttp.ExecutionPort
	InvocationAccepted(context.Context, iam.Principal, string, grouphttp.ExecuteRequest) (bool, error)
}

type groupInvocationAuthority func(context.Context, groups.Invocation) (iam.Principal, error)
type groupInvocationNotice func(context.Context, groups.Invocation) error

func (b *groupChatIM) platformInvocationAuthority(c larkChannelBootstrap) groupInvocationAuthority {
	return func(ctx context.Context, j groups.Invocation) (iam.Principal, error) {
		s := j.Source
		if s.ManagedAgentID != "" || s.Provider != c.Provider || s.TenantID != c.TenantID || s.OrganizationID != c.OrganizationID || s.ConnectionID != c.ConnectionID || s.AppID != c.AppID || s.Issuer != c.Issuer || s.InstallationID != b.installation(c) {
			return iam.Principal{}, groups.ErrForbidden
		}
		p, err := b.identity.ResolveLinkedPrincipal(ctx, iam.ExternalIdentityReference{OrganizationID: s.OrganizationID, ConnectionID: s.ConnectionID, Provider: s.Provider, ExternalTenantID: s.TenantID, Issuer: s.Issuer, Subject: s.SenderID})
		if err != nil {
			return p, err
		}
		if p.SubjectID != j.OwnerID || p.IsService() || p.Status != iam.UserActive || !p.CanAccessWorkspace(j.WorkspaceID) {
			return p, groups.ErrForbidden
		}
		if b.roots == nil {
			return p, groups.ErrWaitingContext
		}
		root, err := b.roots.EnsureRoot(ctx, p)
		if err != nil {
			return p, err
		}
		if root.EmployeeID != j.EmployeeID || root.OwnerUserID != j.OwnerID || root.Kind != employee.Root || root.Lifecycle != employee.Active {
			return p, groups.ErrForbidden
		}
		return p, nil
	}
}

// runInvocations 与投递循环独立，个人机器离线或慢 ACK 不阻塞共享群收发。
func (b *groupChatIM) runInvocations(ctx context.Context, c larkChannelBootstrap, guard func(context.Context) error, authority groupInvocationAuthority, notice groupInvocationNotice) {
	backoff := pollbackoff.NewIdle(time.Second)
	for {
		err := b.processInvocation(ctx, c, guard, authority, notice)
		if err != nil && ctx.Err() == nil {
			slog.Warn("group invocation pending", "provider", c.Provider)
		}
		if err == nil {
			backoff.Reset()
		}
		if _, stopped := backoff.Wait(ctx, nil); stopped {
			return
		}
	}
}

// processInvocation 每次 claim 一项。所有重试都重新恢复当前身份和群/员工授权，原 seq/目标/key 保持冻结。
func (b *groupChatIM) processInvocation(ctx context.Context, c larkChannelBootstrap, guard func(context.Context) error, authority groupInvocationAuthority, notice groupInvocationNotice) error {
	if guard != nil {
		if err := guard(ctx); err != nil {
			return err
		}
	}
	execution, canRecover := b.execution.(groupInvocationExecution)
	if !canRecover || authority == nil {
		return groups.ErrWaitingContext
	}
	j, claimed, err := b.groups.ClaimInvocation(ctx, c.Provider, b.installation(c), groupInvocationLease)
	if err != nil || !claimed {
		return err
	}
	run, cancel := context.WithTimeout(ctx, groupInvocationBudget)
	defer cancel()
	validate := func(ctx context.Context, workspace string) error {
		if err := b.groups.ValidateInvocation(ctx, j); err != nil {
			return err
		}
		if guard != nil {
			if err := guard(ctx); err != nil {
				return err
			}
		}
		p, err := authority(ctx, j)
		if err != nil {
			return err
		}
		if p.SubjectID != j.OwnerID || p.IsService() || p.Status != iam.UserActive || workspace != j.WorkspaceID || !p.CanAccessWorkspace(workspace) {
			return groups.ErrForbidden
		}
		channelGroup, _, err := b.groups.ResolveChannel(ctx, groups.Channel{Provider: j.Source.Provider, InstallationID: j.Source.InstallationID, ExternalGroupID: j.Source.ExternalGroupID})
		if err != nil {
			return err
		}
		canonical, err := b.groups.CanonicalGroupID(ctx, j.GroupID)
		if err != nil {
			return err
		}
		if channelGroup != canonical {
			return groups.ErrForbidden
		}
		group, err := b.groups.Get(ctx, p, j.GroupID)
		if err != nil {
			return err
		}
		if group.Membership.WorkspaceID != j.WorkspaceID {
			return groups.ErrForbidden
		}
		allowed, err := b.allowlist.ChatAllowed(ctx, c.Provider, c.TenantID, j.WorkspaceID, j.Source.ExternalGroupID)
		if err != nil {
			return err
		}
		if !allowed {
			return groups.ErrForbidden
		}
		return nil
	}
	run = context.WithValue(run, groupExecutionAuthorityKey{}, groupExecutionAuthority(validate))
	run = context.WithValue(run, materialFetcherKey{}, b.materialFetcher(c, j))
	err = validate(run, j.WorkspaceID)
	if err == nil && j.FailureCode == "personal_credential_required" {
		err = workspaceagent.ErrPersonalCredentialUnavailable
	}
	if err == nil {
		var p iam.Principal
		p, err = authority(run, j)
		if err == nil && j.SnapshotID == "" {
			snapshot, e := b.groups.Context(run, p, groups.ReadRequest{GroupChatID: j.GroupID, TopicID: j.TopicID, CutoffSeq: &j.Seq})
			err = e
			if err == nil {
				err = b.groups.FreezeInvocationSnapshot(run, j, snapshot.SnapshotID)
				j.SnapshotID = snapshot.SnapshotID
			}
		}
		if err == nil {
			request := grouphttp.ExecuteRequest{WorkspaceID: j.WorkspaceID, GroupChatID: j.GroupID, TopicID: j.TopicID, MessageID: j.MessageID, EmployeeID: j.EmployeeID, SnapshotID: j.SnapshotID, CutoffSeq: j.Seq}
			// 先查受理回执，已受理输入不可因后来的成员变化改写或撤销成“未执行”。
			var accepted bool
			accepted, err = execution.InvocationAccepted(run, p, j.ID, request)
			if err == nil && !accepted {
				// 原cutoff不变，但受众/可见历史变化会产生新snapshot；未受理任务不能无限等旧授权恢复。
				current, e := b.groups.Context(run, p, groups.ReadRequest{GroupChatID: j.GroupID, TopicID: j.TopicID, CutoffSeq: &j.Seq})
				err = e
				if err == nil && current.SnapshotID != j.SnapshotID {
					err = errGroupInvocationContextChanged
				}
			}
			if err == nil && !accepted {
				run = workspaceagent.WithChannelBotDisplayName(run, b.botNames.Resolve(run, c))
				_, err = execution.Execute(run, p, j.ID, request)
			}
		}
	}
	if err == nil {
		return b.groups.FinishInvocation(run, j, "succeeded", "", 0)
	}
	if errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
		if j.FailureCode != "personal_credential_required" {
			if e := b.groups.MarkInvocationCredentialRequired(run, j); e != nil {
				return e
			}
		}
		if e := validate(run, j.WorkspaceID); e != nil {
			return e
		}
		return b.personalCredentialNotice(run, j, authority)
	}
	if errors.Is(err, errGroupInvocationContextChanged) {
		// 提示同样持久进共享outbox，重试复用同一提示；不引用可能已失去读取权限的原消息。
		if e := validate(run, j.WorkspaceID); e != nil {
			return e
		}
		p, e := authority(run, j)
		if e != nil {
			return e
		}
		_, e = b.groups.SendAgent(run, p, groups.SendAgentRequest{SendRequest: groups.SendRequest{GroupChatID: j.GroupID, TopicID: j.TopicID, DeliveryChannel: &groups.Channel{Provider: j.Source.Provider, InstallationID: j.Source.InstallationID, ExternalGroupID: j.Source.ExternalGroupID}, Text: "群成员或历史可见范围已变化，无法继续使用原共享上下文。请重新 @ 发起；已受理工作的状态以工作记录为准。", IdempotencyKey: "invocation-context-changed:" + j.ID}, EmployeeID: j.EmployeeID})
		if e != nil && !errors.Is(e, groups.ErrForbidden) && !errors.Is(e, groups.ErrNotFound) {
			return e
		}
		// 当前写权限已被撤销时不向群释放提示，但任务仍终结，不能循环尝试旧上下文。
		return b.groups.FinishInvocation(run, j, "denied", "context_changed", 0)
	}
	if errors.Is(err, groupmaterials.ErrLimit) {
		if e := validate(run, j.WorkspaceID); e != nil {
			return e
		}
		if e := b.materialLimitNotice(run, j, authority); e != nil {
			return e
		}
	}
	if groupInvocationDenied(err) {
		if notice != nil {
			if e := notice(run, j); e != nil {
				return e
			}
		}
		return b.groups.FinishInvocation(run, j, "denied", "denied", 0)
	}
	// 完成或超时只释放自己的 claim；进程崩溃/取消交给到期接管，不篡改原 native key。
	if ctx.Err() != nil {
		return ctx.Err()
	}
	delay := time.Second * time.Duration(1<<min(j.Attempts, 6))
	code := "waiting"
	if j.FailureCode == "personal_credential_required" {
		code = j.FailureCode
	}
	return errors.Join(err, b.groups.FinishInvocation(ctx, j, "pending", code, delay))
}
func groupInvocationDenied(err error) bool {
	return errors.Is(err, groups.ErrForbidden) || errors.Is(err, groups.ErrNotFound) || errors.Is(err, groups.ErrInvalid) || errors.Is(err, employee.ErrForbidden) || errors.Is(err, employee.ErrNotFound) || errors.Is(err, employee.ErrNotReady) || errors.Is(err, employee.ErrInvalid) || errors.Is(err, iam.ErrForbidden) || errors.Is(err, iam.ErrNotFound)
}

// personalCredentialNotice 使用固定键持久投递提示；写权限撤销时仍终结原调用。
func (b *groupChatIM) personalCredentialNotice(ctx context.Context, j groups.Invocation, authority groupInvocationAuthority) error {
	p, err := authority(ctx, j)
	if err != nil {
		return err
	}
	_, err = b.groups.SendAgent(ctx, p, groups.SendAgentRequest{EmployeeID: j.EmployeeID, SendRequest: groups.SendRequest{
		GroupChatID: j.GroupID, TopicID: j.TopicID,
		DeliveryChannel: &groups.Channel{Provider: j.Source.Provider, InstallationID: j.Source.InstallationID, ExternalGroupID: j.Source.ExternalGroupID},
		Text:            "请先在个人设置中配置自己的 LLM 凭据，然后重新 @ 发起。", IdempotencyKey: "invocation-personal-credential:" + j.ID,
	}})
	if err != nil && !errors.Is(err, groups.ErrForbidden) && !errors.Is(err, groups.ErrNotFound) {
		return err
	}
	return b.groups.FinishInvocation(ctx, j, "denied", "personal_credential_required", 0)
}

type groupCollectionPolicy interface {
	CollectionAllowed(context.Context, string, string, string) (bool, error)
}

func (b *groupChatIM) collect(ctx context.Context, c larkChannelBootstrap, event conversation.InboundEvent) (bool, error) {
	policy, ok := b.allowlist.(groupCollectionPolicy)
	if !ok {
		return false, groups.ErrForbidden
	}
	allowed, err := policy.CollectionAllowed(ctx, c.OrganizationID, c.Provider, event.ExternalChatID)
	if err != nil || !allowed {
		return false, err
	}
	// root_id 等于本消息只描述输出位置，输入仍是发起前的主群讨论。
	thread := event.ExternalThreadID
	if thread == event.ExternalMessageID {
		thread = ""
	}
	text := event.RawText
	if text == "" {
		text = event.Text
	}
	if event.UnsupportedContent {
		text = "[不支持的消息类型：已收录作者和消息引用，正文未解析]"
	}
	if len(event.Attachments) > 0 && event.UnsupportedContent {
		text = "[群附件消息：材料等待任务发起人选用]"
	}
	_, err = b.groups.Collect(ctx, groups.CollectRequest{GroupCoverage: string(event.GroupCoverage), Attachments: event.Attachments, UnsupportedContent: event.UnsupportedContent, Channel: groups.Channel{NamespaceID: groups.ChannelNamespace(c.Provider, c.OrganizationID, c.TenantID), Provider: c.Provider, InstallationID: b.installation(c), ExternalGroupID: event.ExternalChatID, ChatName: event.ExternalChatName}, Author: groupExternalAuthor(c, event), ExternalMessageID: event.ExternalMessageID, ExternalThreadID: thread, Text: text})
	return err == nil, err
}

func (b *groupChatIM) collectionChannel(c larkChannelBootstrap, chat string) groups.Channel {
	return groups.Channel{NamespaceID: groups.ChannelNamespace(c.Provider, c.OrganizationID, c.TenantID), Provider: c.Provider, InstallationID: b.installation(c), ExternalGroupID: chat}
}

func groupExternalAuthor(c larkChannelBootstrap, event conversation.InboundEvent) gc.ExternalAuthor {
	return gc.ExternalAuthor{Provider: c.Provider, TenantID: c.TenantID, AppID: c.AppID, Subject: event.SenderExternalID}
}
