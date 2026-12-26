package lark

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	channeltypes "github.com/larksuite/oapi-sdk-go/v3/channel/types"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

// roleIdentityTimeout 限制 Bot 身份读取，避免 Start 在供应商无响应时无限挂起。
const roleIdentityTimeout = 10 * time.Second

// BotIdentityReader 是官方 channel.Channel 的 GetBotIdentity 窄接缝。
//
// 之所以不并入 ChannelTransport：现有测试替身和旧的平台助手路径不需要它，
// 角色模式则必须有它才能构造，缺失时 newSDKAdapter 拒绝，而不是跳过校验。
//
// 官方实现返回单个 *BotIdentity 而没有 error：首次读取失败返回 nil；之后刷新
// 失败会回退到旧缓存（TTL 30 分钟）。所以本适配器只在 Start 里、传输层建连
// 之前调用它，首次读取是真实的 bot/v3/info 结果；重连时它只能证明“本会话最初
// 核对过的身份”，不声称每次重连都重新读取。
type BotIdentityReader interface {
	GetBotIdentity(context.Context) *channeltypes.BotIdentity
}

// roleModeEnabled 返回适配器是否作为角色 Bot 连接运行。零值适配器（包括测试直接
// 构造的）是旧的平台助手模式。
func (adapter *SDKAdapter) roleModeEnabled() bool {
	return adapter != nil && !adapter.config.RoleIngress.IsZero()
}

// validateRoleConfig 在构造时完整校验角色配置。零值直接通过（旧模式）；一旦有任何
// 角色字段，就要求五个字段齐全、连接命名空间等于 TenantID、AppID 存在、没有 Actions，
// 且传输层能读取 Bot 身份。任何一项不满足都拒绝，不回落旧模式。
func validateRoleConfig(config SDKConfig, transport ChannelTransport) error {
	active, err := config.RoleIngress.Mode()
	if err != nil {
		return err
	}
	if !active {
		if config.RoleActions != nil {
			return imgateway.ErrInvalid
		}
		return nil
	}
	if strings.TrimSpace(config.AppID) == "" || config.RoleIngress.ExternalScope != strings.TrimSpace(config.TenantID) || config.Actions != nil {
		return imgateway.ErrInvalid
	}
	if _, ok := transport.(BotIdentityReader); !ok {
		return imgateway.ErrInvalid
	}
	return nil
}

// roleState 是角色 adapter 的一次性生命周期：idle → running → closed。closed 是
// 终态，与官方 ws.Client 的 terminal 合同一致——Stop 或运行结束后实例永久封闭，
// 重连或新配置由 factory 创建新的 adapter 承接，不支持同实例重启。
type roleState uint8

const (
	roleIdle roleState = iota
	roleRunning
	roleClosed
)

// roleLifecycle 串行化生命周期。mu 只保护下列字段，绝不在持锁时调用
// transport.Start/Stop、身份读取或任何回调：官方 Start 同步阻塞整个运行期，
// 回调（ready/事件）也可能重入适配器。因为 closed 是终态且在 Stop 开始时就
// 设置，Stop 阻塞在传输层期间任何 Start 都被拒绝，旧 Stop 也不可能停到新运行。
type roleLifecycle struct {
	mu       sync.Mutex
	state    roleState
	verified bool // 仅 running 时有意义：本次运行已核对 Bot 身份
	cancel   context.CancelFunc
}

// roleGateOpen 报告运行中且已核对身份。它是入站、出站和“已连接”上报共用的
// 唯一判据。
func (adapter *SDKAdapter) roleGateOpen() bool {
	adapter.role.mu.Lock()
	defer adapter.role.mu.Unlock()
	return adapter.role.state == roleRunning && adapter.role.verified
}

// startRole 执行角色模式的唯一一次运行。
//
// 生命周期合同：
//  1. 只有 idle 可以 Start；running → ErrConflict，closed（已 Stop、已失败或已
//     结束）→ ErrForbidden，且都不读取身份、不启动传输层；
//  2. 以可取消的 runCtx 读取 Bot 身份；读取期间 Stop 会置 closed 并取消 runCtx；
//  3. 读取结果只有在仍处于 running 时才生效，否则不启动传输层；
//  4. 官方 transport.Start 同步阻塞到运行结束，因此它返回（无论 nil 还是错误）就
//     意味着连接已经结束，必须立刻置 closed 关门；
//  5. 身份读取失败、不一致同样置 closed，不启动传输层。
func (adapter *SDKAdapter) startRole(ctx context.Context) error {
	if active, err := adapter.config.RoleIngress.Mode(); err != nil || !active {
		return imgateway.ErrInvalid
	}
	reader, ok := adapter.transport.(BotIdentityReader)
	if !ok {
		return imgateway.ErrInvalid
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	adapter.role.mu.Lock()
	switch adapter.role.state {
	case roleRunning:
		adapter.role.mu.Unlock()
		return imgateway.ErrConflict
	case roleClosed:
		adapter.role.mu.Unlock()
		return fmt.Errorf("%w: role adapter is closed; open a new adapter to reconnect", imgateway.ErrForbidden)
	}
	adapter.role.state, adapter.role.cancel = roleRunning, cancel
	adapter.role.mu.Unlock()
	defer adapter.closeRole()

	if err := adapter.verifyRoleIdentity(runCtx, reader); err != nil {
		return err
	}
	adapter.role.mu.Lock()
	if adapter.role.state != roleRunning {
		adapter.role.mu.Unlock()
		return fmt.Errorf("%w: connection was stopped before its identity was verified", imgateway.ErrIdentityUnverified)
	}
	adapter.role.verified = true
	adapter.role.mu.Unlock()
	return adapter.transport.Start(runCtx)
}

// closeRole 把 adapter 永久置为 closed 并取消在途运行；可重复调用。它先关门，
// 调用方随后再（不持锁）停止传输层。
func (adapter *SDKAdapter) closeRole() {
	adapter.role.mu.Lock()
	adapter.role.state, adapter.role.verified = roleClosed, false
	cancel := adapter.role.cancel
	adapter.role.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// verifyRoleIdentity 读取 Bot 的真实身份并与冻结的 ExternalBotID 精确比较，不改变
// 任何门状态，由 startRole 根据运行代次决定结果是否生效。空值、读取失败、不一致
// 都返回 ErrIdentityUnverified。它不依赖 SDK 自带的回声过滤：SDK 读取身份失败时
// 该过滤同样失效。
func (adapter *SDKAdapter) verifyRoleIdentity(ctx context.Context, reader BotIdentityReader) error {
	readCtx, cancel := context.WithTimeout(ctx, roleIdentityTimeout)
	defer cancel()
	identity := reader.GetBotIdentity(readCtx)
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: identity read was canceled", imgateway.ErrIdentityUnverified)
	}
	if identity == nil || identity.OpenID == "" {
		return fmt.Errorf("%w: Bot identity could not be read", imgateway.ErrIdentityUnverified)
	}
	if identity.OpenID != adapter.config.RoleIngress.ExternalBotID {
		return fmt.Errorf("%w: Bot identity does not match the frozen external Bot", imgateway.ErrIdentityUnverified)
	}
	return nil
}

// connectedReportAllowed 决定 SDK 的 ready/reconnected 能否被报告为已连接。旧模式
// 始终允许；角色模式要求当前运行已核对身份，避免“SDK ready”被误当作身份校验成功。
func (adapter *SDKAdapter) connectedReportAllowed() bool {
	return !adapter.roleModeEnabled() || adapter.roleGateOpen()
}

// roleEnvelope 是从官方 P2MessageReceiveV1 原始事件读出的可信头部和发送者。
type roleEnvelope struct {
	appID, headerTenantKey, tenantKey, senderType string
	openID, unionID, userID                       string
}

func derefString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// roleEnvelopeOf 只信任 SDK 解析出的原始事件；NormalizedMessage 的 UserID 等字段
// 已经丢失 sender_type 与命名空间，不足以判断。缺少原始事件时返回 false。
func roleEnvelopeOf(message *channeltypes.NormalizedMessage) (roleEnvelope, bool) {
	raw, ok := message.RawEvent.(*larkim.P2MessageReceiveV1)
	if !ok || raw == nil || raw.EventV2Base == nil || raw.EventV2Base.Header == nil || raw.Event == nil || raw.Event.Sender == nil {
		return roleEnvelope{}, false
	}
	header, sender := raw.EventV2Base.Header, raw.Event.Sender
	headerTenantKey := strings.TrimSpace(header.TenantKey)
	senderTenantKey := strings.TrimSpace(derefString(sender.TenantKey))
	if senderTenantKey == "" {
		senderTenantKey = headerTenantKey
	}
	envelope := roleEnvelope{appID: header.AppID, headerTenantKey: headerTenantKey, tenantKey: senderTenantKey, senderType: derefString(sender.SenderType)}
	if sender.SenderId != nil {
		envelope.openID, envelope.unionID, envelope.userID = derefString(sender.SenderId.OpenId), derefString(sender.SenderId.UnionId), derefString(sender.SenderId.UserId)
	}
	return envelope, true
}

// senderKind 只把 sender_type 明确为 "user" 的事件当作人类；"bot"/"app" 是 Bot，
// 空值或任何其他值都是未知，不能触发模型。
func (envelope roleEnvelope) senderKind() imgateway.SenderKind {
	switch envelope.senderType {
	case "user":
		return imgateway.SenderKindUser
	case "bot", "app":
		return imgateway.SenderKindBot
	default:
		return imgateway.SenderKindUnknown
	}
}

// admitRoleMessage 是角色模式下唯一的入站门，在任何 InboundHook 之前执行。
//
// 输入 → 输出（admit=false 且 err=nil 表示已丢弃，不落库、不调用 hook/领域）：
//   - 身份尚未核对 → ErrIdentityUnverified；
//   - 缺少原始事件、header.app_id 缺失或与当前应用不符 → ErrForbidden；
//   - sender_type 不是明确的 user，或发送者 open_id 是自身 Bot → 丢弃；
//   - 否则返回带可信角色身份的规范化事件。
//
// 飞书控制应用可见范围，Fusion 不再次按 header/sender 的企业字段准入。
// 连接命名空间只来自适配器配置；原始 tenant 字段或正文不能改写该命名空间。
func (adapter *SDKAdapter) admitRoleMessage(message *channeltypes.NormalizedMessage) (imgateway.InboundEvent, bool, error) {
	if !adapter.roleGateOpen() {
		return imgateway.InboundEvent{}, false, imgateway.ErrIdentityUnverified
	}
	if message == nil {
		return imgateway.InboundEvent{}, false, imgateway.ErrInvalid
	}
	role := adapter.config.RoleIngress
	envelope, ok := roleEnvelopeOf(message)
	if !ok {
		return imgateway.InboundEvent{}, false, imgateway.ErrForbidden
	}
	// 官方传输验真之后仍要核对接收应用，防止事件被注入另一个 Bot 的连接。
	if envelope.appID == "" || envelope.appID != adapter.config.AppID {
		return imgateway.InboundEvent{}, false, imgateway.ErrForbidden
	}
	if envelope.senderKind() != imgateway.SenderKindUser || envelope.openID == role.ExternalBotID {
		return imgateway.InboundEvent{}, false, nil
	}
	if envelope.openID == "" {
		return imgateway.InboundEvent{}, false, imgateway.ErrInvalid
	}
	event, err := normalizeSDKMessage(adapter.config.Provider, adapter.config.TenantID, adapter.withTrustedMentions(message, envelope))
	if err != nil {
		return imgateway.InboundEvent{}, false, err
	}
	event.ConnectionID, event.ManagedAgentID, event.ExternalScope = role.ConnectionID, role.ManagedAgentID, role.ExternalScope
	event.ReceiverExternalBotID, event.BindingGeneration = role.ExternalBotID, role.BindingGeneration
	event.SenderKind = imgateway.SenderKindUser
	event.SenderOpenID, event.SenderUnionID, event.SenderUserID, event.SenderTenantKey = envelope.openID, envelope.unionID, envelope.userID, envelope.tenantKey
	event.ReceiverTenantKey = envelope.headerTenantKey
	adapter.unionCache.record(envelope.openID, envelope.unionID)
	if !event.Valid() {
		return imgateway.InboundEvent{}, false, imgateway.ErrInvalid
	}
	return event, true, nil
}

// withTrustedMentions 返回消息副本：发送者固定为原始 open_id，@Bot 判定改由冻结的
// ExternalBotID 精确比较得到，不依赖 SDK 的 MentionedBot/IsBot（读取身份失败时
// SDK 不会设置它们）。原消息不被修改。
func (adapter *SDKAdapter) withTrustedMentions(message *channeltypes.NormalizedMessage, envelope roleEnvelope) *channeltypes.NormalizedMessage {
	trusted := *message
	trusted.UserID = envelope.openID
	trusted.MentionedBot = false
	trusted.Mentions = make([]channeltypes.Mention, len(message.Mentions))
	for index, mention := range message.Mentions {
		mention.IsBot = mention.OpenID != "" && mention.OpenID == adapter.config.RoleIngress.ExternalBotID
		trusted.MentionedBot = trusted.MentionedBot || mention.IsBot
		trusted.Mentions[index] = mention
	}
	return &trusted
}

// authorizeRoleReply 在角色模式发送前核对冻结身份与首期能力边界。
//
// 输入 → 输出：身份未核对/已停止 → ErrIdentityUnverified；Reply 的连接、角色 Bot、
// scope、Bot 外部身份或代次与适配器当前配置不完全一致 → ErrForbidden（不改投当前
// 连接）；带按钮的交互卡、回答操作、控制/问题/任务草稿卡 → ErrForbidden，因为这些
// 按钮的回调没有连接维度。普通文本和进度回复不受影响。
func (adapter *SDKAdapter) authorizeRoleReply(reply imgateway.Reply) error {
	if !adapter.roleGateOpen() {
		return imgateway.ErrIdentityUnverified
	}
	if reply.RoleIngress() != adapter.config.RoleIngress {
		return imgateway.ErrForbidden
	}
	if reply.Interaction != nil {
		return imgateway.ErrForbidden
	}
	if reply.View != nil && (reply.View.Control != nil || reply.View.Question != nil || reply.View.TaskDraft != nil || reply.View.AgentRun != nil) {
		return imgateway.ErrForbidden
	}
	if adapter.config.RoleActions == nil && (reply.AnswerActions || assistantTurn(reply) != nil || reply.ScheduleProposal != nil) {
		return imgateway.ErrForbidden
	}
	return nil
}
