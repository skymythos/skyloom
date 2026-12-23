package connevent

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// linearName 是 Linear Connector 的 provider 标识，与 trackerconnector.ProviderLinear 一致。
	linearName = "linear"
	// linearSignatureHeader 携带 HMAC-SHA256(raw body) 的十六进制签名（无前缀）。
	linearSignatureHeader = "Linear-Signature"
	// linearDeliveryHeader 是每次投递的唯一 ID，用作事件幂等 ID。
	linearDeliveryHeader = "Linear-Delivery"
	// linearTimestampHeader 是投递时间的毫秒 Unix 时间戳，用于 ±60s 重放窗口。
	linearTimestampHeader = "Linear-Timestamp"
	// linearEventHeader 是实体类型（Issue/Comment/...），payload.type 缺失时回退。
	linearEventHeader = "Linear-Event"
	// linearTimestampWindow 是允许的投递时间偏差；Linear 文档建议 ±1 分钟。
	linearTimestampWindow = time.Minute
)

// linearProvider 实现 Linear Webhook 的验签与归一化。
//
// 验签使用 Linear-Signature（HMAC-SHA256(raw body, secret) 的十六进制摘要）与
// Linear-Timestamp 重放窗口；缺签名头、非法 hex、时间戳缺失或越界一律失败。
type linearProvider struct{}

// Name 返回 provider 标识。
func (linearProvider) Name() string { return linearName }

// Verify 校验 Linear 的签名与投递时间窗。
//
// 输入 secret 是部署根密钥为 (workspace, connector, provider) 派生的 64 位 hex 密钥；
// headers 必须带 Linear-Signature 与 Linear-Timestamp（毫秒）。
// 输出：签名匹配且 |now-timestamp| ≤ 60s 时返回 nil；其余失败统一返回 ErrSignature。
// 边界：常量时间比较摘要；serverNow 由测试替换，生产使用 UTC 服务器时间。
func (linearProvider) Verify(secret string, headers http.Header, rawBody []byte) error {
	if secret == "" || headers == nil {
		return ErrSignature
	}
	provided, err := hex.DecodeString(strings.TrimSpace(headers.Get(linearSignatureHeader)))
	if err != nil || len(provided) != sha256.Size {
		return ErrSignature
	}
	millis, err := strconv.ParseInt(strings.TrimSpace(headers.Get(linearTimestampHeader)), 10, 64)
	if err != nil {
		return ErrSignature
	}
	delta := serverNow().Sub(time.UnixMilli(millis).UTC())
	if delta > linearTimestampWindow || delta < -linearTimestampWindow {
		return ErrSignature
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(rawBody)
	if !hmac.Equal(mac.Sum(nil), provided) {
		return ErrSignature
	}
	return nil
}

// Normalize 把已验签的 Linear 投递转换成平台事件。
//
// 输入 headers 可带 Linear-Delivery（幂等 ID）与 Linear-Event（实体类型回退）；
// rawBody 是 Linear 的数据变更 payload。输出：Type=linear.<resource>.<action>
// （resource 来自 payload.type，action 来自 payload.action），Subject 是 team key，
// ID 缺投递头时回退 body 的 SHA-256，OccurredAt 优先 createdAt、再 webhookTimestamp，
// 最后回退服务器时间；Data 是按 resource 裁剪的扁平字段。
//
// 失败：非法 JSON、resource/action 缺失或不符合事件类型字符集时返回包装 ErrInvalid。
// 副作用：无；不修改 headers/rawBody，不写库。
func (linearProvider) Normalize(headers http.Header, rawBody []byte) (Normalized, error) {
	if headers == nil {
		return Normalized{}, fmt.Errorf("%w: missing Linear headers", ErrInvalid)
	}
	var payload linearPayload
	if err := json.Unmarshal(rawBody, &payload); err != nil {
		return Normalized{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	resource := strings.ToLower(strings.TrimSpace(payload.Type))
	if resource == "" {
		resource = strings.ToLower(strings.TrimSpace(headers.Get(linearEventHeader)))
	}
	action := strings.ToLower(strings.TrimSpace(payload.Action))
	if resource == "" || action == "" || !eventTypeSegment(resource) || !eventTypeSegment(action) {
		return Normalized{}, fmt.Errorf("%w: Linear payload has an invalid type or action", ErrInvalid)
	}
	delivery := strings.TrimSpace(headers.Get(linearDeliveryHeader))
	if delivery == "" {
		delivery = deliveryFallback(rawBody)
	}
	normalized := Normalized{
		ID:         delivery,
		Type:       linearName + "." + resource + "." + action,
		Subject:    payload.subject(),
		OccurredAt: payload.occurredAt(),
		Data:       payload.data(resource, action),
	}
	if err := normalized.validate(); err != nil {
		return Normalized{}, err
	}
	return normalized, nil
}

// eventTypeSegment 约束 resource/action 只使用可被触发器精确匹配的字符：
// 小写字母、数字、下划线与连字符。不符合时拒绝，避免生成无法订阅的类型。
func eventTypeSegment(value string) bool {
	if value == "" || len(value) > 40 {
		return false
	}
	for _, char := range value {
		if char >= 'a' && char <= 'z' || char >= '0' && char <= '9' || char == '_' || char == '-' {
			continue
		}
		return false
	}
	return true
}

// deliveryFallback 在 provider 未给投递 ID 时，用 raw body 的 SHA-256 派生稳定 ID，
// 保证同一 payload 重投仍按幂等处理。
func deliveryFallback(rawBody []byte) string {
	digest := sha256.Sum256(rawBody)
	return hex.EncodeToString(digest[:])
}

// linearEventFamily 是一组共享 data 字段的 Linear 实体；Linear 用 payload.type 区分
// 实体（Issue/Comment/...），用 payload.action 区分 create/update/remove。
type linearEventFamily struct {
	resource    string
	description string
	fields      []Field
}

// linearEventActions 是 Linear 数据变更 webhook 的固定 action 集合。
var linearEventActions = []string{"create", "update", "remove"}

// linearEventFamilies 是受支持的 Linear 资源。新增 resource 时必须同时补充 data
// 映射与目录字段，否则该资源的事件仍会入队但无法从 Console 目录订阅。
var linearEventFamilies = []linearEventFamily{
	{
		resource:    "issue",
		description: "Linear Issue 的创建、更新与删除。",
		fields: linearFields(
			Field{Name: "issue_identifier", Type: "string", Description: "Issue identifier，如 ENG-123。"},
			Field{Name: "issue_title", Type: "string", Description: "标题，截断到 1KiB。"},
			Field{Name: "issue_url", Type: "string", Description: "Issue 页面地址。"},
			Field{Name: "issue_state", Type: "string", Description: "工作流状态名，如 In Progress。"},
			Field{Name: "team", Type: "string", Description: "团队 key，如 ENG；与订阅 subject 一致。"},
			Field{Name: "assignee", Type: "string", Description: "负责人名称；未分配时省略。"},
			Field{Name: "issue_description", Type: "string", Description: "Issue 描述 Markdown，截断到 8KiB。"},
		),
	},
	{
		resource:    "comment",
		description: "Linear 评论的创建、更新与删除。",
		fields: linearFields(
			Field{Name: "issue_identifier", Type: "string", Description: "所属 Issue identifier。"},
			Field{Name: "issue_title", Type: "string", Description: "所属 Issue 标题，截断到 1KiB。"},
			Field{Name: "issue_url", Type: "string", Description: "所属 Issue 页面地址。"},
			Field{Name: "comment_body", Type: "string", Description: "评论正文，截断到 8KiB。"},
		),
	},
	{
		resource:    "project",
		description: "Linear Project 的创建、更新与删除。",
		fields: linearFields(
			Field{Name: "project_name", Type: "string", Description: "项目名称，截断到 1KiB。"},
			Field{Name: "project_state", Type: "string", Description: "项目状态，如 planned、started。"},
			Field{Name: "project_url", Type: "string", Description: "项目页面地址。"},
			Field{Name: "project_description", Type: "string", Description: "项目描述，截断到 8KiB。"},
		),
	},
	{
		resource:    "cycle",
		description: "Linear Cycle（迭代）的创建、更新与删除。",
		fields: linearFields(
			Field{Name: "cycle_name", Type: "string", Description: "Cycle 名称。"},
			Field{Name: "cycle_number", Type: "number", Description: "Cycle 序号。"},
		),
	},
	{
		resource:    "document",
		description: "Linear Document 的创建、更新与删除。",
		fields: linearFields(
			Field{Name: "document_title", Type: "string", Description: "文档标题，截断到 1KiB。"},
			Field{Name: "document_url", Type: "string", Description: "文档页面地址。"},
		),
	},
	{
		resource:    "issuelabel",
		description: "Linear Issue Label 的创建、更新与删除。",
		fields: linearFields(
			Field{Name: "label_name", Type: "string", Description: "标签名称。"},
		),
	},
}

// linearEventCatalog 把 family 展开成精确事件类型：每个 resource 的每个 action 一条。
func linearEventCatalog() []EventType {
	var events []EventType
	for _, family := range linearEventFamilies {
		for _, action := range linearEventActions {
			events = append(events, EventType{
				Type:        linearName + "." + family.resource + "." + action,
				Description: family.description,
				Fields:      cloneFields(family.fields),
			})
		}
	}
	return events
}

// linearFields 返回 Linear 事件的完整字段描述：通用字段在前，family 字段在后。
func linearFields(extra ...Field) []Field {
	fields := make([]Field, 0, len(extra)+4)
	fields = append(fields,
		Field{Name: "action", Type: "string", Description: "Linear action：create、update 或 remove。"},
		Field{Name: "resource", Type: "string", Description: "Linear 实体类型的小写形式，如 issue、comment。"},
		Field{Name: "actor", Type: "string", Description: "执行变更的用户名称。"},
		Field{Name: "url", Type: "string", Description: "payload 提供的实体 URL。"},
	)
	return append(fields, extra...)
}
