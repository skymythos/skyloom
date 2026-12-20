package automation

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// PlatformBotConnectorPrefix 保留平台 Bot 来源命名空间，不能作为外部 Webhook 接入。
const PlatformBotConnectorPrefix = "platform-bot-"

// PlatformBotConnectorID 绑定实际应用；凭据轮换不换来源，租户、应用或 API 区域切换后旧来源失效。
func PlatformBotConnectorID(organization, provider, tenant, app, domain string) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{organization, provider, tenant, app, domain}, "\x00")))
	return PlatformBotConnectorPrefix + hex.EncodeToString(sum[:16])
}

// IsPlatformBotConnector 判断来源是否位于平台 Bot 的保留命名空间。
func IsPlatformBotConnector(id string) bool { return strings.HasPrefix(id, PlatformBotConnectorPrefix) }

// PlatformBotEventSource 是面向流程作者的接入投影，不暴露 App ID 或凭据。
type PlatformBotEventSource struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Enabled  bool   `json:"enabled"`
}
