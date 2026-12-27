package imgateway

import "context"

// AdapterConfig 由现有进程装配。事件先经过平台路由；未消费的事件交给
// HandleInbound，排队回复每次发送前调用 AuthorizeDelivery 复核当前权限。
// 这两个回调缺失时插件必须拒绝启动，不允许协议适配器自行推断授权。
type AdapterConfig struct {
	// Role 模式的 TenantID 沿用字段名，值为冻结的 ExternalScope，不是供应商企业身份。
	Provider, TenantID, AppID, AppSecret, Domain string
	BotToken, SigningSecret                      string
	// AppToken 用于 Slack Socket Mode（xapp-...）；非空时启用出向 WebSocket 长连接，无需公网 HTTP 回调。
	AppToken string
	// BotID/BotSecret 用于企业微信智能机器人；RobotCode 冻结钉钉机器人标识，适配器仍须核验可信回调。
	BotID, BotSecret, RobotCode string
	OnState                     func(string, error)
	HandleInbound               func(context.Context, InboundEvent) error
	AuthorizeDelivery           func(context.Context, Outbox) error
	Cards                       ProgressCardStore
	Actions                     CardActionHandler
	RoleSetup                   RoleSetupHandler
	RoleActions                 RoleCardActionHandler
	InboundHook                 func(context.Context, InboundEvent) (InboundEvent, bool, error)
	ThreadPolicy                func(context.Context, string, string, string, string) (bool, error)
	BotReplies                  ReplyDeliveryStore
	GroupLifecycle              func(context.Context, GroupLifecycleEvent) error
	MessageLifecycle            func(context.Context, MessageLifecycleEvent) error
	// RoleIngress 非零时适配器作为“角色 Bot 连接”运行：入站身份、回复身份和 Bot
	// 外部身份核对都以它为准，且不接受 Actions、旧 Outbox 路径。零值保持组织平台
	// Bot 的原有行为；只填部分字段会被拒绝，不会回落到旧模式。
	RoleIngress RoleIngress
}

// Adapter 是静态插件的进程内接口。Start/Stop 管理连接，Send 方法仅投递已有
// 业务结果；模型执行、会话选择和平台权限不属于插件。投递失败由宿主原租约恢复。
type Adapter interface {
	Start(context.Context) error
	Stop(context.Context) error
	SendOutbox(context.Context, Outbox) error
	SendBotReply(context.Context, Reply) error
}

// OneShotVerifier 允许无常驻长连接的临时适配器实例在主动发送前执行一次供应商身份校验。
type OneShotVerifier interface {
	VerifyReady(context.Context) error
}

// IsLarkProvider 判断提供方是否共用飞书/Lark 协议；仅用于能力分支，不能合并配置或身份命名空间。
func IsLarkProvider(provider string) bool {
	return provider == "lark" || provider == "feishu"
}

// SupportsGroupCollection 仅列出本程序支持的群消息渠道；收录仍需验真、连接围栏和群治理授权。
func SupportsGroupCollection(provider string) bool {
	switch provider {
	case "lark", "feishu", "slack", "wecom", "dingtalk":
		return true
	default:
		return false
	}
}

// MessageCoverage 描述实际接入可提供的消息范围，不承诺供应商未投递的历史。
type MessageCoverage string

const (
	CoverageSubscribedMessages MessageCoverage = "subscribed_messages"
	CoverageMentionsOnly       MessageCoverage = "mentions_only"
)

// Capabilities 描述适配器已实现的协议能力；实际可用性仍受安装权限和订阅限制。
// Streaming 包含同一消息的增量修订；MessageUpdates 表示可在断流后继续更新原消息。
type Capabilities struct {
	Streaming, Threads, Actions, Files bool
	MessageUpdates                     bool
	GroupMessages                      MessageCoverage
}
type Provider struct {
	ID           string
	Capabilities Capabilities
	Open         func(AdapterConfig) (Adapter, error)
}

// Registry 只接收编译期注册的 Provider。构造后只读，可由多个配置会话共享。
// 重复提供方或缺少工厂拒绝构造；未知提供方不能回退到其他租户的实现。
type Registry struct{ providers map[string]Provider }

func NewRegistry(providers ...Provider) (*Registry, error) {
	registry := &Registry{providers: make(map[string]Provider, len(providers))}
	for _, provider := range providers {
		if provider.ID == "" || provider.Open == nil {
			return nil, ErrInvalid
		}
		if _, exists := registry.providers[provider.ID]; exists {
			return nil, ErrConflict
		}
		registry.providers[provider.ID] = provider
	}
	return registry, nil
}
func (registry *Registry) Open(config AdapterConfig) (Adapter, error) {
	if registry == nil {
		return nil, ErrInvalid
	}
	provider, ok := registry.providers[config.Provider]
	if !ok {
		return nil, ErrNotFound
	}
	// 半配置的角色身份在进入任何插件前拒绝，避免被当作组织平台 Bot 打开。
	if _, err := config.RoleIngress.Mode(); err != nil {
		return nil, err
	}
	return provider.Open(config)
}
func (registry *Registry) Capabilities(provider string) (Capabilities, bool) {
	if registry == nil {
		return Capabilities{}, false
	}
	entry, ok := registry.providers[provider]
	return entry.Capabilities, ok
}
