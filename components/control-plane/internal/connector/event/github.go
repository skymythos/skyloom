package connevent

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

const (
	// githubName 是 GitHub Connector 的 provider 标识，与 gitconnector.ProviderGitHub 一致。
	githubName = "github"
	// githubSignatureHeader 携带 HMAC-SHA256 十六进制签名，值形如 sha256=<hex>。
	githubSignatureHeader = "X-Hub-Signature-256"
	// githubEventHeader 是触发的事件名（如 push、pull_request、issues）。
	githubEventHeader = "X-GitHub-Event"
	// githubDeliveryHeader 是每次投递的全局唯一 GUID，用作事件幂等 ID。
	githubDeliveryHeader = "X-GitHub-Delivery"
	// githubSignaturePrefix 是 GitHub 签名头的固定前缀，大小写敏感。
	githubSignaturePrefix = "sha256="
)

// githubProvider 实现 GitHub Webhook 的验签与归一化。
//
// 验签只接受 X-Hub-Signature-256（HMAC-SHA256(raw body)），不使用废弃的 SHA-1 头；
// 缺头、前缀不对、十六进制非法、长度不是 32 字节或摘要不匹配一律失败。
type githubProvider struct{}

// Name 返回 provider 标识，事件来源与目录都使用它。
func (githubProvider) Name() string { return githubName }

// Verify 校验 GitHub 的 X-Hub-Signature-256。
//
// 输入 secret 是部署根密钥为 (workspace, connector, provider) 派生的 64 位 hex 密钥，
// headers 与 rawBody 是一次原始投递。成功返回 nil；任何失败都返回包装 ErrSignature
// 的错误，入口统一回答 401，不区分缺头与签名错误。
// input → output：
//
//	(secret, sha256=757107…, "Hello, World!") → nil
//	(secret, 缺失/前缀不是 sha256=/十六进制非法/摘要不同) → ErrSignature
//
// 边界：使用 hmac.Equal 常量时间比较，调用方不得在验签前解析 body。
func (githubProvider) Verify(secret string, headers http.Header, rawBody []byte) error {
	if secret == "" || headers == nil {
		return ErrSignature
	}
	encoded, found := strings.CutPrefix(strings.TrimSpace(headers.Get(githubSignatureHeader)), githubSignaturePrefix)
	if !found {
		return ErrSignature
	}
	provided, err := hex.DecodeString(encoded)
	if err != nil || len(provided) != sha256.Size {
		return ErrSignature
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(rawBody)
	if !hmac.Equal(mac.Sum(nil), provided) {
		return ErrSignature
	}
	return nil
}

// Normalize 把已验签的 GitHub 投递转换成平台事件。
//
// 输入 headers 必须带非空的 X-GitHub-Delivery 与 X-GitHub-Event，rawBody 是 GitHub
// 的 JSON payload。输出事件的 ID 是 delivery id，Type 是 github.<event>（带 action
// 时追加 .<action>，如 github.pull_request.opened），Subject 是仓库 full_name，
// OccurredAt 优先取 payload 时间、缺失时回退服务器时间，Data 是按事件 family 裁剪后的
// 扁平字段。未知 GitHub 事件也接受，只保留仓库、发送者与 action 等通用字段。
//
// 失败：缺投递/事件头、payload 不是 JSON、头部或字段超限时返回包装 ErrInvalid 的错误。
// 副作用：无；不写库、不修改 headers 与 rawBody。
func (githubProvider) Normalize(headers http.Header, rawBody []byte) (Normalized, error) {
	if headers == nil {
		return Normalized{}, fmt.Errorf("%w: missing GitHub headers", ErrInvalid)
	}
	delivery := strings.TrimSpace(headers.Get(githubDeliveryHeader))
	event := strings.TrimSpace(headers.Get(githubEventHeader))
	if delivery == "" || event == "" {
		return Normalized{}, fmt.Errorf("%w: missing %s or %s", ErrInvalid, githubDeliveryHeader, githubEventHeader)
	}
	var payload githubPayload
	if err := json.Unmarshal(rawBody, &payload); err != nil {
		return Normalized{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	normalized := Normalized{
		ID:         delivery,
		Type:       githubEventType(event, payload.Action),
		Subject:    payload.Repository.FullName,
		OccurredAt: payload.occurredAt(event),
		Data:       payload.data(event),
	}
	if err := normalized.validate(); err != nil {
		return Normalized{}, err
	}
	return normalized, nil
}

// githubEventType 把事件头与 payload action 拼成精确事件类型。push 等无 action 的
// 事件得到 github.push；带 action 的事件得到 github.pull_request.opened。
func githubEventType(event, action string) string {
	eventType := githubName + "." + event
	if action != "" {
		eventType += "." + action
	}
	return eventType
}
