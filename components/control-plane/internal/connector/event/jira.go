package connevent

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	// jiraName 是 Jira Connector 的 provider 标识，与 trackerconnector.ProviderJira 一致。
	jiraName = "jira"
	// jiraSignatureHeader 是 Jira admin webhook 的 HMAC 签名头（WebSub 形态）。
	jiraSignatureHeader = "X-Hub-Signature"
	// jiraDeliveryHeader 是 Jira 在重试间保持不变的投递 ID，用作事件幂等 ID。
	jiraDeliveryHeader = "X-Atlassian-Webhook-Identifier"
	// jiraEventPrefix 是部分 webhookEvent 值的固定前缀，如 jira:issue_created。
	jiraEventPrefix = "jira:"
)

// jiraProvider 实现 Jira Cloud admin webhook 的验签与归一化。
//
// 首期只支持 admin webhook 的 HMAC 路径：部署管理员必须把入口派生密钥填进
// Jira webhook 的 secret 字段；未配置 secret 的投递没有签名头，入口统一拒绝。
// OAuth 2.0 动态 webhook（JWT bearer）不在本期范围。
type jiraProvider struct{}

// Name 返回 provider 标识。
func (jiraProvider) Name() string { return jiraName }

// Verify 校验 Jira admin webhook 的 X-Hub-Signature。
//
// 官方文档（external-apis.md §C1）的 WebSub 形态是 method=signature，即
// `sha256=<hex>`；部分网关/旧集成发送不带方法前缀的裸 hex。两种形态都按
// HMAC-SHA256(raw body, secret) 校验并常量时间比较；sha1 等弱算法直接拒绝。
// TODO(P5 实测)：真实 Jira Cloud 租户若发送其他形态（例如多段签名列表），
// 需要按实测头值补充解析并回归；当前两种形态已在报告中标注。
func (jiraProvider) Verify(secret string, headers http.Header, rawBody []byte) error {
	if secret == "" || headers == nil {
		return ErrSignature
	}
	provided, ok := jiraSignature(headers.Get(jiraSignatureHeader))
	if !ok {
		return ErrSignature
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(rawBody)
	if !hmac.Equal(mac.Sum(nil), provided) {
		return ErrSignature
	}
	return nil
}

// jiraSignature 解析 X-Hub-Signature，支持两种常见形态：
//   - `sha256=<hex>`：WebSub method=signature，Jira 文档示例；
//   - `<hex>`：部分代理/旧集成省略方法前缀。
//
// 其他方法（如 sha1）或非法 hex/长度返回 false，由 Verify 统一按签名失败处理。
func jiraSignature(value string) ([]byte, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, false
	}
	encoded := value
	if method, digest, found := strings.Cut(value, "="); found {
		if !strings.EqualFold(strings.TrimSpace(method), "sha256") {
			return nil, false
		}
		encoded = digest
	}
	provided, err := hex.DecodeString(strings.TrimSpace(encoded))
	if err != nil || len(provided) != sha256.Size {
		return nil, false
	}
	return provided, true
}

// Normalize 把已验签的 Jira admin webhook 投递转换成平台事件。
//
// 输入 headers 可带 X-Atlassian-Webhook-Identifier（幂等 ID）；rawBody 是 Jira
// admin webhook payload。输出：Type=jira.<webhookEvent 归一>（去掉 `jira:` 前缀，
// 如 jira:issue_created → jira.issue_created），Subject 是 project key，
// OccurredAt 取 payload.timestamp（毫秒）回退服务器时间，Data 是扁平常用字段。
//
// 失败：非法 JSON、webhookEvent 缺失或不符合事件类型字符集时返回包装 ErrInvalid。
// 副作用：无；不修改 headers/rawBody，不写库。
func (jiraProvider) Normalize(headers http.Header, rawBody []byte) (Normalized, error) {
	if headers == nil {
		return Normalized{}, fmt.Errorf("%w: missing Jira headers", ErrInvalid)
	}
	var payload jiraPayload
	if err := json.Unmarshal(rawBody, &payload); err != nil {
		return Normalized{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	event := normalizeJiraEvent(payload.WebhookEvent)
	if event == "" || !eventTypeSegment(event) {
		return Normalized{}, fmt.Errorf("%w: Jira payload has an invalid webhookEvent", ErrInvalid)
	}
	delivery := strings.TrimSpace(headers.Get(jiraDeliveryHeader))
	if delivery == "" {
		delivery = deliveryFallback(rawBody)
	}
	normalized := Normalized{
		ID:         delivery,
		Type:       jiraName + "." + event,
		Subject:    payload.subject(),
		OccurredAt: payload.occurredAt(),
		Data:       payload.data(event),
	}
	if err := normalized.validate(); err != nil {
		return Normalized{}, err
	}
	return normalized, nil
}

// normalizeJiraEvent 把 webhookEvent 归一为小写蛇形名称：去掉 `jira:` 前缀，
// 保留 Jira 的事件名（issue_created、comment_updated 等）。
func normalizeJiraEvent(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	return strings.TrimPrefix(value, jiraEventPrefix)
}

// jiraEventFamily 是一组共享 data 字段的 Jira webhook 事件。
type jiraEventFamily struct {
	events      []string
	description string
	fields      []Field
}

// jiraEventFamilies 是首期支持的 Jira admin webhook 事件子集。Normalize 也接受
// 目录外的 webhookEvent（type 仍为 jira.<event>），但 Console 只能订阅目录内类型。
var jiraEventFamilies = []jiraEventFamily{
	{
		events:      []string{"issue_created", "issue_updated", "issue_deleted"},
		description: "Jira Issue 的创建、更新与删除（admin webhook）。",
		fields:      jiraFields(),
	},
	{
		events:      []string{"comment_created", "comment_updated", "comment_deleted"},
		description: "Jira 评论的创建、更新与删除。",
		fields: jiraFields(
			Field{Name: "comment_body", Type: "string", Description: "评论正文，截断到 8KiB。"},
		),
	},
	{
		events:      []string{"attachment_created", "attachment_deleted"},
		description: "Jira 附件的创建与删除。",
		fields: jiraFields(
			Field{Name: "attachment_name", Type: "string", Description: "附件文件名。"},
			Field{Name: "attachment_url", Type: "string", Description: "附件 API 地址。"},
		),
	},
	{
		events:      []string{"issuelink_created", "issuelink_deleted"},
		description: "Jira Issue 链接的创建与删除。",
		fields:      jiraFields(),
	},
	{
		events:      []string{"worklog_created", "worklog_updated", "worklog_deleted"},
		description: "Jira 工作日志的创建、更新与删除。",
		fields:      jiraFields(),
	},
}

// jiraEventCatalog 把 family 展开成精确事件类型列表。
func jiraEventCatalog() []EventType {
	var events []EventType
	for _, family := range jiraEventFamilies {
		for _, event := range family.events {
			events = append(events, EventType{
				Type:        jiraName + "." + event,
				Description: family.description,
				Fields:      cloneFields(family.fields),
			})
		}
	}
	return events
}

// jiraFields 返回 Jira 事件的通用字段（项目、Issue 与触发用户），family 字段追加在后。
func jiraFields(extra ...Field) []Field {
	fields := make([]Field, 0, len(extra)+8)
	fields = append(fields,
		Field{Name: "webhook_event", Type: "string", Description: "Jira 原始 webhookEvent 值。"},
		Field{Name: "issue_key", Type: "string", Description: "Issue key，如 PRJ-123。"},
		Field{Name: "issue_summary", Type: "string", Description: "Issue 标题，截断到 1KiB。"},
		Field{Name: "issue_status", Type: "string", Description: "Issue 状态名，如 In Progress。"},
		Field{Name: "issue_url", Type: "string", Description: "Issue 浏览地址，由 payload.issue.self 推导。"},
		Field{Name: "project_key", Type: "string", Description: "项目 key；与订阅 subject 一致。"},
		Field{Name: "project_name", Type: "string", Description: "项目名称。"},
		Field{Name: "user", Type: "string", Description: "触发变更的用户显示名。"},
	)
	return append(fields, extra...)
}

// jiraTimestamp 把毫秒时间戳转换为 UTC 时间；0 表示 payload 缺失。
func jiraTimestamp(millis int64) (time.Time, bool) {
	if millis <= 0 {
		return time.Time{}, false
	}
	return time.UnixMilli(millis).UTC(), true
}
