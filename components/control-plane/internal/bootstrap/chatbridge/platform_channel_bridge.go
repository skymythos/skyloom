package chatbridge

import (
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// ChannelDomain 返回与企业连接器 IdentityLink.Issuer 严格一致的平台域名。
func ChannelDomain(region, provider, larkOverride string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "slack":
		return "https://slack.com"
	case "dingtalk":
		return "https://login.dingtalk.com"
	case "wecom":
		return "https://login.work.weixin.qq.com"
	}
	if override := strings.TrimRight(strings.TrimSpace(larkOverride), "/"); override != "" {
		return override
	}
	if strings.EqualFold(strings.TrimSpace(region), "lark") || strings.TrimSpace(region) == "" && strings.EqualFold(strings.TrimSpace(provider), "lark") {
		return "https://open.larksuite.com"
	}
	return "https://open.feishu.cn"
}

// SlackPlatformWebhookBridge 将 Slack HTTP 签名回调转发给当前活跃的平台 Slack 适配器。
type SlackPlatformWebhookBridge struct {
	handler atomic.Pointer[http.Handler]
}

// Attach 挂载当前活跃会话适配器；返回解绑函数，确保配置换代后旧适配器不再接单。
func (b *SlackPlatformWebhookBridge) Attach(adapter any) func() {
	if b == nil {
		return func() {}
	}
	h, ok := adapter.(http.Handler)
	if !ok {
		return func() {}
	}
	ptr := &h
	b.handler.Store(ptr)
	return func() {
		b.handler.CompareAndSwap(ptr, nil)
	}
}

func (b *SlackPlatformWebhookBridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if b == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	ptr := b.handler.Load()
	if ptr == nil || *ptr == nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	(*ptr).ServeHTTP(w, r)
}

// ApplyPlatformChannelCredentials 将组织级平台 Bot 凭据映射至 AdapterConfig。
func ApplyPlatformChannelCredentials(dst *imgateway.AdapterConfig, src imgateway.ChannelConfig) {
	dst.BotToken = src.BotToken
	dst.SigningSecret = src.SigningSecret
	dst.AppToken = src.AppToken
	dst.BotID = src.BotID
	dst.BotSecret = src.BotSecret
	dst.RobotCode = src.RobotCode
	if strings.EqualFold(strings.TrimSpace(src.Provider), "slack") && strings.TrimSpace(src.BotID) != "" {
		dst.AppID = strings.TrimSpace(src.BotID)
	}
}

// PlatformChannelAppID 返回用于绑定 PlatformBotConnectorID 与适配器校验的应用 ID。
func PlatformChannelAppID(provider, appID, botID string) string {
	p := strings.ToLower(strings.TrimSpace(provider))
	if p == "slack" || p == "wecom" {
		if trimmed := strings.TrimSpace(botID); trimmed != "" {
			return trimmed
		}
	}
	return strings.TrimSpace(appID)
}
