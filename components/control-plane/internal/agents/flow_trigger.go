package agentsservice

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// 编排 Webhook 的固定名称。入口路径带工作区，因为定义 ID 只在工作区内唯一。
const (
	// flowWebhookSuccessorLink 指向替代旧 Webhook 的接口，随 Webhook 的 202 响应返回。
	flowWebhookSuccessorLink = `</api/v1/agent-flows/run-create>; rel="successor-version"`
	// FlowIngressPathPrefix 是编排 Webhook 在 /hooks/cowork/ 下的路径前缀。
	FlowIngressPathPrefix = "flows/"
	// FlowWebhookSourcePrefix 是编排 Webhook 事件来源的前缀。部署配置的静态来源不能使用它。
	FlowWebhookSourcePrefix = "webhook:"
	// FlowWebhookEventType 是编排 Webhook 事件的类型。
	FlowWebhookEventType = "flow.webhook"
	// FlowScheduleIngressPathPrefix 是编排定时入口在 /hooks/cowork/ 下的路径前缀。CronJob 向这个入口发送事件。
	FlowScheduleIngressPathPrefix = "flow-schedules/"
	// FlowScheduleSourcePrefix 是编排定时事件来源的前缀。部署配置的静态来源不能使用它。
	FlowScheduleSourcePrefix = "flow-schedule:"
	// FlowScheduleEventType 是编排定时事件的类型。
	FlowScheduleEventType = "flow.schedule"
	// minFlowWebhookRootBytes 是根密钥的最小长度，与定时编排的根密钥相同。
	minFlowWebhookRootBytes = 32
	// maxFlowSubscriptionIDLen 是订阅 ID 的上限，与事件订阅合同一致。
	maxFlowSubscriptionIDLen = 100
	// flowEventSubscriptionSuffix 是 event 触发器派生订阅 ID 的固定段。
	flowEventSubscriptionSuffix = "evt-"
)

// flowEntry 是编排的一种入口：Webhook 或定时。label 是密钥派生消息中定义 ID 前面的标签，
// 所以两种入口的密钥不同，持有 Webhook 密钥的管理员不能冒充定时触发。
type flowEntry struct{ path, source, eventType, label string }

var (
	webhookEntry  = flowEntry{path: FlowIngressPathPrefix, source: FlowWebhookSourcePrefix, eventType: FlowWebhookEventType, label: "flow/"}
	scheduleEntry = flowEntry{path: FlowScheduleIngressPathPrefix, source: FlowScheduleSourcePrefix, eventType: FlowScheduleEventType, label: "flow-schedule/"}
)

// flowEntryFor 返回触发方式对应的入口。manual、event 和 nil 没有 flow 入口：
// event 触发器由 Connector 入口驱动，不为它派生本地 Webhook 或定时入口。
func flowEntryFor(t *automation.Trigger) (flowEntry, bool) {
	switch {
	case t == nil:
		return flowEntry{}, false
	case t.Kind == automation.TriggerWebhook:
		return webhookEntry, true
	case t.Kind == automation.TriggerSchedule:
		return scheduleEntry, true
	}
	return flowEntry{}, false
}

func (e flowEntry) sourceOf(workspaceID, definitionID string) string {
	return e.source + workspaceID + "/" + definitionID
}

// secret 从根密钥派生这个入口的签名密钥。消息绑定工作区、入口标签和定义 ID。
func (e flowEntry) secret(rootSecret, workspaceID, definitionID string) (string, error) {
	if len(rootSecret) < minFlowWebhookRootBytes || workspaceID == "" || definitionID == "" {
		return "", ErrUnavailable
	}
	mac := hmac.New(sha256.New, []byte(rootSecret))
	mac.Write([]byte(workspaceID + ":" + e.label + definitionID))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

// FlowScheduleIngressPath 返回一个编排定时入口的完整路径。
func FlowScheduleIngressPath(workspaceID, definitionID string) string {
	return "/hooks/cowork/" + FlowScheduleIngressPathPrefix + workspaceID + "/" + definitionID
}

// FlowScheduleSecret 返回一个编排定时入口的签名密钥。CronJob 的 Secret 写入这个值。
func FlowScheduleSecret(rootSecret, workspaceID, definitionID string) (string, error) {
	return scheduleEntry.secret(rootSecret, workspaceID, definitionID)
}

// FlowWebhooks 是编排 Webhook 的签名与地址依赖。RootSecret 与定时编排共用根密钥；
// 生产通过 ResolveBaseURL 每次读取平台设置，空地址只返回路径，读取失败原样返回。
type FlowWebhooks struct {
	RootSecret     string
	BaseURL        string
	ResolveBaseURL func(context.Context) (string, error)
}

func (f FlowWebhooks) publicBaseURL(ctx context.Context) (string, error) {
	if f.ResolveBaseURL != nil {
		return f.ResolveBaseURL(ctx)
	}
	return f.BaseURL, nil
}

// FlowTriggerView 是 flow-trigger-get 的响应。Secret 只返回给工作区管理员。
// event 触发器返回 Connector 入口地址、Connector ID 和订阅的事件类型，WebhookURL 指向
// /hooks/connectors/<connectorId>，Secret 不由工作区 API 返回。
type FlowTriggerView struct {
	Kind        string   `json:"kind"`
	WebhookURL  string   `json:"webhookUrl,omitempty"`
	Secret      string   `json:"secret,omitempty"`
	ConnectorID string   `json:"connectorId,omitempty"`
	EventTypes  []string `json:"eventTypes,omitempty"`
}

func flowSubscriptionID(definitionID string) string { return "flow-" + definitionID }

func flowIngressPath(workspaceID, definitionID string) string {
	return "/hooks/cowork/" + FlowIngressPathPrefix + workspaceID + "/" + definitionID
}

// flowWebhookSecret 从根密钥派生一个编排的 Webhook 密钥。
func flowWebhookSecret(rootSecret, workspaceID, definitionID string) (string, error) {
	return webhookEntry.secret(rootSecret, workspaceID, definitionID)
}

// derivedEventSubscriptionPrefix 是 event 触发器派生订阅的 ID 前缀，后接 definition ID。
func derivedEventSubscriptionPrefix(definitionID string) string {
	return "flow-" + definitionID + "-" + flowEventSubscriptionSuffix
}

// eventSubscriptionID 是 event 触发器为 (connectorID, eventType) 分配的稳定订阅 ID：
// flow-<definitionId>-evt-<8 位 hex>。
//
// 原因：ID 必须稳定（重复发布命中同一行）且不超过订阅合同的 100 字节；用事件类型序号会
// 因增删事件漂移，所以摘要固定使用完整的 definition ID + Connector ID + 事件类型。
// definition ID 过长时只截断可读前缀部分，摘要仍覆盖完整 ID，截断不会合并两条订阅。
//
// input → output：
//
//	("triage", "github-com", "github.push") → "flow-triage-evt-1a2b3c4d"（稳定值）
//	(100 字节 ID, ...) → 总长 100 字节的 ID
func eventSubscriptionID(definitionID, connectorID, eventType string) string {
	sum := sha256.Sum256([]byte(definitionID + "\x00" + connectorID + "\x00" + eventType))
	suffix := flowEventSubscriptionSuffix + hex.EncodeToString(sum[:4])
	budget := maxFlowSubscriptionIDLen - len("flow-") - 1 - len(suffix)
	definitionPart := sanitizeSubscriptionIDPart(definitionID)
	if len(definitionPart) > budget {
		definitionPart = definitionPart[:budget]
	}
	return "flow-" + definitionPart + "-" + suffix
}

// sanitizeSubscriptionIDPart 把 definition ID 中订阅 ID 允许集之外的字符替换成 "-"。
// definition ID 合同本身只允许 [A-Za-z0-9_-]，这里兜底历史或直写数据。
func sanitizeSubscriptionIDPart(value string) string {
	var b strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

// normalizedEventTypes 去重并排序事件类型，空值返回空切片。
// 排序让目标订阅集合的生成顺序稳定；去重兜底重复写入的数据，使重复发布不改变订阅代次。
func normalizedEventTypes(types []string) []string {
	normalized := make([]string, 0, len(types))
	seen := map[string]bool{}
	for _, eventType := range types {
		eventType = strings.TrimSpace(eventType)
		if eventType == "" || seen[eventType] {
			continue
		}
		seen[eventType] = true
		normalized = append(normalized, eventType)
	}
	sort.Strings(normalized)
	return normalized
}

// eventConnectorProvider 解析 event 触发器的部署级 Connector provider。
// 输入：Connector ID；输出：provider（如 github）。
// 未注入 Connector 目录时返回 ErrUnavailable；未知或禁用的 Connector 返回 ErrInvalid；
// 目录查询失败原样返回，由调用方按依赖故障处理。
func (s *Service) eventConnectorProvider(ctx context.Context, connectorID string) (string, error) {
	if s.Connectors == nil {
		return "", ErrUnavailable
	}
	provider, enabled, err := s.Connectors.ResolveEventConnector(ctx, connectorID)
	if err != nil {
		return "", err
	}
	if !enabled || provider != "github" && provider != "linear" && provider != "jira" {
		return "", fmt.Errorf("%w: event connector %q is unknown or disabled", ErrInvalid, connectorID)
	}
	return provider, nil
}

// checkFlowTrigger 在发布前确认触发入口可以使用：Webhook 和定时入口需要根密钥，
// event 触发器还需要可解析且启用的 Connector、可用的根密钥，以及映射到流程参数的 mapping。
// 原因：入口在请求时才派生密钥和解析 Connector，发布时就失败可以避免保存一个永远不触发的定义。
func (s *Service) checkFlowTrigger(ctx context.Context, def automation.Definition) error {
	if def.Trigger == nil {
		return nil
	}
	if def.Trigger.Kind == automation.TriggerEvent {
		return s.checkEventFlowTrigger(ctx, def)
	}
	if _, ok := flowEntryFor(def.Trigger); ok && len(s.Webhooks.RootSecret) < minFlowWebhookRootBytes {
		return ErrUnavailable
	}
	return nil
}

// checkEventFlowTrigger 检查 event 触发器：根密钥、Connector、配置验证证据与参数映射。
// 事件类型、subject 与 mapping 的长短边界已由合同校验。
func (s *Service) checkEventFlowTrigger(ctx context.Context, def automation.Definition) error {
	if len(s.Webhooks.RootSecret) < minFlowWebhookRootBytes {
		return ErrUnavailable
	}
	provider, err := s.eventConnectorProvider(ctx, def.Trigger.ConnectorID)
	if err != nil {
		return err
	}
	for _, eventType := range def.Trigger.EventTypes {
		if !strings.HasPrefix(eventType, provider+".") {
			return fmt.Errorf("%w: event type does not belong to connector provider", ErrInvalid)
		}
	}
	if provider != "github" && def.Trigger.Filters != nil {
		return fmt.Errorf("%w: branch and label filters require GitHub", ErrInvalid)
	}
	if err = s.checkConnectorEventEvidence(ctx, def.WorkspaceID, def.Trigger.ConnectorID, provider); err != nil {
		return err
	}
	if err := validateEventRepository(def); err != nil {
		return err
	}
	return validateEventTriggerMapping(def)
}

// checkConnectorEventEvidence 要求目标 Connector 在当前部署密钥下已有一次成功验签的
// 投递证据。仅“启用 + 能派生密钥”不等于 provider 侧已配置 Webhook，所以发布和恢复
// 都不能省略这一步。根密钥轮换后指纹不再匹配，配置需要重新验证。
// 未装配证据读取端口时返回 ErrUnavailable，不能把缺少依赖视为已验证。
func (s *Service) checkConnectorEventEvidence(ctx context.Context, workspaceID, connectorID, provider string) error {
	settingsLookup := s.EventSettings
	if settingsLookup == nil && s.Events != nil {
		settingsLookup = s.Events
	}
	if settingsLookup == nil {
		return ErrUnavailable
	}
	settings, err := settingsLookup.WebhookSettings(ctx, connectorID)
	if err != nil {
		return err
	}
	if !settings.Enabled {
		return fmt.Errorf("%w: connector webhook is disabled", ErrInvalid)
	}
	lookup := s.EventEvidence
	if lookup == nil && s.Events != nil {
		lookup = s.Events
	}
	if lookup == nil {
		return ErrUnavailable
	}
	secret, err := GlobalConnectorEventSecret(s.Webhooks.RootSecret, connectorID, provider)
	if err != nil {
		return ErrUnavailable
	}
	verification, found, err := lookup.ConnectorEventVerification(ctx, GlobalConnectorEventScope, connectorID)
	if err != nil {
		return err
	}
	if !found || verification.Provider != provider || verification.SecretFingerprint != ConnectorEventSecretFingerprint(secret) {
		return fmt.Errorf("%w: event connector %q has no verified webhook delivery", ErrInvalid, connectorID)
	}
	return nil
}

// validateEventTriggerMapping 确认 mapping 的每个键都是流程参数且不是状态参数。
// 键必须能被运行准入识别，否则事件到达后只会得到 event_input_mapping_failed 路由。
func validateEventTriggerMapping(def automation.Definition) error {
	parameters := map[string]bool{}
	for _, field := range automation.ParameterFields(def.Graph) {
		parameters[field.Name] = true
	}
	for name := range def.Trigger.Mapping {
		if !parameters[name] || reservedStateInput(def, name) {
			return fmt.Errorf("%w: event trigger mapping parameter %q is not a flow parameter", ErrInvalid, name)
		}
	}
	return nil
}

// syncFlowTrigger 让派生订阅与发布的触发方式一致。webhook 和 schedule 写入启用的单条订阅，
// 执行身份是发布者；webhook 把每个参数映射到事件 data 中的同名字段，定时事件不带参数。
// event 写入每个 (connectorId, eventType) 一条派生订阅；其它方式停用全部派生事件订阅。
// 所有分支都是幂等的，所以重复发布不改变订阅代次。
func (s *Service) syncFlowTrigger(ctx context.Context, p iam.Principal, revision automation.Revision) error {
	if s.Events == nil {
		return nil
	}
	def := revision.Definition
	if def.Trigger != nil && def.Trigger.Kind == automation.TriggerEvent {
		return s.syncEventFlowTrigger(ctx, p, def)
	}
	if err := s.syncSingleFlowSubscription(ctx, p, def); err != nil {
		return err
	}
	// 触发器不再是 event：停用旧的派生事件订阅，否则旧事件类型会继续创建 Run。
	return s.Events.disableDerivedSubscriptionsExcept(ctx, def.WorkspaceID, def.ID, nil)
}
