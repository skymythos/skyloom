// Package connevent 把外部 Connector（GitHub/Linear/Jira）的 Webhook 投递转换成平台事件。
//
// 它只负责两件与 provider 相关的事：用 provider 自己的签名方案证明投递来自该 provider，
// 再把 provider 的异构 payload 裁剪成扁平、字段稳定的平台事件。工作区、来源与幂等键的
// 归属由入口（internal/agents）从路径和部署配置决定，Provider 不能选择租户。
//
// 设计原因：不同 provider 的签名头、事件命名和数据形状差异很大，但事件队列只接受
// automation.Event。把差异收敛在一个可插拔的 Provider 接口里，入口 handler 就只需要
// “验签 → 归一化 → 入队”，新增 provider 不必修改入口。
package connevent

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// 事件字段上限与工作区事件队列一致；超出的事件在归一化阶段拒绝，入口映射为 400。
const (
	// MaxDeliveryIDBytes 是事件 ID（provider delivery id）的最大字节数。
	MaxDeliveryIDBytes = 200
	// MaxTypeBytes 是归一化后事件类型的最大字节数。
	MaxTypeBytes = 100
	// MaxSubjectBytes 是归一化后事件主题的最大字节数。
	MaxSubjectBytes = 200
	// MaxEventBytes 是归一化后事件 JSON（含补齐字段）的最大字节数。
	MaxEventBytes = 256 << 10

	// maxTextBytes 是标题、URL 等普通文本字段的截断长度。
	maxTextBytes = 1024
	// maxBodyBytes 是 issue/PR/评论正文的截断长度。
	maxBodyBytes = 8 << 10
)

var (
	// ErrInvalid 表示投递的 payload 无法转换成平台事件（缺关键头、非法 JSON、超限）。
	ErrInvalid = errors.New("invalid connector event")
	// ErrSignature 表示 provider 签名缺失、格式错误或不匹配。
	ErrSignature = errors.New("invalid connector event signature")
)

// Normalized 是一个 provider payload 归一化后的平台事件，不含 workspace 与 source：
// 这两项由入口路径和 Connector 定义决定，投递方不能自行指定。
//
// 字段上限在 Normalize 内校验：ID≤200、Type≤100、Subject≤200、OccurredAt 非零、
// 归一化后 JSON≤256KiB。任一不满足都返回 ErrInvalid，入口映射为 400。
type Normalized struct {
	ID         string         `json:"id"`
	Type       string         `json:"type"`
	Subject    string         `json:"subject,omitempty"`
	OccurredAt time.Time      `json:"occurredAt"`
	Data       map[string]any `json:"data"`
}

// Provider 是一种外部事件来源的适配器。
//
// Verify 证明一次投递来自持有派生签名密钥的 provider：
// 输入 secret、HTTP 头与原始 body；成功返回 nil，失败返回包装 ErrSignature 的错误。
// 调用方必须在解析 body 之前调用它，且不能把失败原因回传给投递方（统一 401）。
//
// Normalize 把已验证的投递转换成平台事件：
// 输入 HTTP 头与原始 body；成功返回通过上限校验的 Normalized；
// payload 非法或缺 provider 事件头时返回包装 ErrInvalid 的错误（入口映射为 400）。
// 它必须保持幂等且无副作用，data 只放 string/number/bool 叶子，数组不得作为映射中间节点。
type Provider interface {
	Name() string
	Verify(secret string, headers http.Header, rawBody []byte) error
	Normalize(headers http.Header, rawBody []byte) (Normalized, error)
}

// providers 是可插拔的 provider 表：GitHub、Linear 与 Jira 共用同一事件入口。
// 新增 provider 时在此登记即可，入口 handler 通过 Lookup 选择适配器，未知
// provider 按不可用处理。
var providers = map[string]Provider{
	githubName: githubProvider{},
	linearName: linearProvider{},
	jiraName:   jiraProvider{},
}

// verificationEventTypes 是只证明 provider 配置正确、不进入事件队列的投递类型。
// GitHub 创建 Webhook 时会发送 ping，它带正常签名但没有业务含义；入口记录配置
// 验证后直接返回，不写入事件队列。
var verificationEventTypes = map[string]bool{
	githubName + ".ping": true,
}

// IsVerificationEvent 报告归一化事件类型是否只是配置验证投递。
func IsVerificationEvent(eventType string) bool { return verificationEventTypes[eventType] }

// HasPayloadObject 报告原始投递是否是非空 JSON 对象。
//
// 原因：HMAC 验签只证明投递方持有密钥，不证明 payload 有实际内容；空 body、
// null 和 {} 都能通过某些 provider 的验签。入口用它拒绝无意义投递，避免把
// 空 payload 记成“配置已验证”。GitHub ping 的真实 payload 含 zen/hook_id 等
// 键，因此仍会通过。
func HasPayloadObject(rawBody []byte) bool {
	var object map[string]json.RawMessage
	if json.Unmarshal(rawBody, &object) != nil {
		return false
	}
	return len(object) > 0
}

// Lookup 返回指定 provider 的适配器。未知 provider 返回 false；入口把它与
// “未知或禁用的 Connector”同样按 401 响应，避免暴露 connector 配置细节。
func Lookup(name string) (Provider, bool) {
	provider, ok := providers[name]
	return provider, ok
}

// validate 校验归一化结果是否满足事件队列的字段上限。入口还会由 EventQueue.Accept
// 再校验一次（那里能看到补齐的 workspace/source），这里提前拒绝以便返回 400 而不是 500。
func (n Normalized) validate() error {
	switch {
	case n.ID == "" || len(n.ID) > MaxDeliveryIDBytes:
		return fmt.Errorf("%w: delivery id must be 1..%d bytes", ErrInvalid, MaxDeliveryIDBytes)
	case n.Type == "" || len(n.Type) > MaxTypeBytes:
		return fmt.Errorf("%w: event type must be 1..%d bytes", ErrInvalid, MaxTypeBytes)
	case len(n.Subject) > MaxSubjectBytes:
		return fmt.Errorf("%w: subject must be at most %d bytes", ErrInvalid, MaxSubjectBytes)
	case n.OccurredAt.IsZero():
		return fmt.Errorf("%w: occurredAt must not be zero", ErrInvalid)
	}
	raw, err := json.Marshal(n)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if len(raw) > MaxEventBytes {
		return fmt.Errorf("%w: normalized event must be at most %d bytes", ErrInvalid, MaxEventBytes)
	}
	return nil
}

// serverNow 返回归一化事件缺失投递时间时使用的服务器时间。调用方在测试中替换它，
// 以便断言“payload 无时间字段时回退服务器时间”。
var serverNow = func() time.Time { return time.Now().UTC() }
