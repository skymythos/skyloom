package automation

import (
	"fmt"
	"math"
	"regexp"
	"time"
)

// 运行策略的取值上限。
const (
	maxPolicyTimeoutMinutes = 1440
	maxPolicyBudgetUSD      = 10000
)

// 触发方式。manual 只能手动运行；schedule 按 Cron 定时运行；webhook 由签名的 HTTP 请求运行；
// event 由部署级 Connector 的 provider Webhook 事件运行（如 github.pull_request.opened）。
const (
	TriggerManual   = "manual"
	TriggerSchedule = "schedule"
	TriggerWebhook  = "webhook"
	TriggerEvent    = "event"
)

// event 触发器的取值上限。每个 eventTypes 条目派生一条订阅，所以数量必须受限；
// subject 与 mapping 复用事件订阅合同中的上限。
const (
	maxTriggerEventTypes    = 64
	maxTriggerEventTypeLen  = 100
	maxTriggerSubjectLen    = 200
	maxTriggerMappingFields = 64
	maxTriggerMappingPath   = 200
)

// eventConnectorIDPattern 是部署级 Connector ID 的形状，与 Connector 入口的路径段约束一致。
var eventConnectorIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

// triggerEventTypePattern 是精确事件类型的字符集，例如 github.pull_request.opened。
var triggerEventTypePattern = regexp.MustCompile(`^[a-z0-9_.-]+$`)

// Trigger 是编排的触发方式。nil 与 manual 相同。
//
// 原因：event 触发器的四个新字段都由 omitempty 编码，旧 revision 的 JSON 不含它们，
// 所以旧 revision 摘要不变；一旦写入新字段，新 revision 的摘要按预期改变。
type Trigger struct {
	Kind string `json:"kind"`
	// Cron 是 5 段 Cron 表达式，只用于 schedule。
	Cron string `json:"cron,omitempty"`
	// Timezone 是 IANA 时区名，只用于 schedule；空值表示 UTC。
	Timezone string `json:"timezone,omitempty"`
	// ConnectorID 是 event 触发器监听的部署级 Connector ID（如 github-com）。事件来源由
	// Connector 的 provider 决定，即 connector:<provider>:<connectorID>。
	ConnectorID string `json:"connectorId,omitempty"`
	// EventTypes 是 event 触发器订阅的精确事件类型（如 github.pull_request.opened）；
	// 必须 1–64 个、去重，每项不超过 100 字节。
	EventTypes []string `json:"eventTypes,omitempty"`
	// Subject 是 event 触发器的精确主题过滤（如 owner/repo）；空值表示不限制。
	Subject string `json:"subject,omitempty"`
	// Mapping 把流程参数名映射到事件 data 的点路径。键必须是流程参数名，值以 "." 分段，
	// 只能经过 map 层级；参数类型与必填仍由运行准入校验。
	Mapping map[string]string `json:"mapping,omitempty"`
	Filters *EventFilters     `json:"filters,omitempty"`
}

// ValidateTrigger 检查触发方式；nil 表示手动。schedule 要求 ParseCron 接受的 Cron 和可以加载的时区。
// manual、webhook 和 schedule 不能带 Cron/时区以外的 event 字段；event 要求非空的 Connector ID、
// 1–64 个合法的精确事件类型，并限制 subject、mapping 的大小与路径长度。
//
// 保存草稿和发布都用这个检查。合法输入只被读取，不会被改写；事件类型去重与排序由
// 发布同步负责，重复发布因此保持订阅代次不变。
// input → output：
//
//	{Kind:"event",ConnectorID:"github-com",EventTypes:["github.push"]} → nil
//	{Kind:"event",ConnectorID:"GitHub",EventTypes:["github.push"]} → error
//	{Kind:"schedule",Cron:"0 9 * * *",ConnectorID:"github-com"} → error
func ValidateTrigger(t *Trigger) error {
	if t == nil {
		return nil
	}
	switch t.Kind {
	case TriggerManual, TriggerWebhook:
		if err := validateNonEventTriggerFields(t); err != nil {
			return err
		}
		if t.Cron != "" || t.Timezone != "" {
			return fmt.Errorf("trigger cron and timezone apply only to schedule")
		}
		return nil
	case TriggerSchedule:
		if err := validateNonEventTriggerFields(t); err != nil {
			return err
		}
		if _, err := ParseCron(t.Cron); err != nil {
			return fmt.Errorf("trigger %w", err)
		}
		if _, err := time.LoadLocation(t.Timezone); err != nil {
			return fmt.Errorf("trigger timezone %q is unknown", t.Timezone)
		}
		return nil
	case TriggerEvent:
		return validateEventTrigger(t)
	}
	return fmt.Errorf("trigger kind must be manual, schedule, webhook or event")
}

// validateNonEventTriggerFields 拒绝 manual、webhook 和 schedule 上的 event 专属字段。
// 原因：这些字段只在 event 触发器中生效，静默忽略会让用户以为过滤或映射已经配置。
func validateNonEventTriggerFields(t *Trigger) error {
	if t.ConnectorID != "" || len(t.EventTypes) > 0 || t.Subject != "" || len(t.Mapping) > 0 || t.Filters != nil {
		return fmt.Errorf("trigger connectorId, eventTypes, subject and mapping apply only to event")
	}
	return nil
}

// validateEventTrigger 检查 event 触发器的字段。它不解析 Connector 是否存在、是否启用，
// 也不校验 mapping 的键是否属于流程参数：那两项需要运行环境，由发布前的服务检查完成。
func validateEventTrigger(t *Trigger) error {
	if t.Cron != "" || t.Timezone != "" {
		return fmt.Errorf("trigger cron and timezone must be empty for event")
	}
	if !eventConnectorIDPattern.MatchString(t.ConnectorID) {
		return fmt.Errorf("trigger connectorId %q is invalid", t.ConnectorID)
	}
	if err := validateEventTypeList(t.EventTypes); err != nil {
		return err
	}
	if len(t.Subject) > maxTriggerSubjectLen {
		return fmt.Errorf("trigger subject must be at most %d bytes", maxTriggerSubjectLen)
	}
	if err := ValidateEventFilters(t.Filters); err != nil {
		return err
	}
	return validateEventFieldMapping(t.Mapping)
}

// validateEventTypeList 检查 1–64 个合法、互不重复的精确事件类型。
func validateEventTypeList(types []string) error {
	if len(types) == 0 || len(types) > maxTriggerEventTypes {
		return fmt.Errorf("trigger eventTypes must contain 1–%d exact event types", maxTriggerEventTypes)
	}
	seen := map[string]bool{}
	for _, eventType := range types {
		if len(eventType) == 0 || len(eventType) > maxTriggerEventTypeLen || !triggerEventTypePattern.MatchString(eventType) {
			return fmt.Errorf("trigger eventTypes item %q is invalid", eventType)
		}
		if seen[eventType] {
			return fmt.Errorf("trigger eventTypes contains duplicate %q", eventType)
		}
		seen[eventType] = true
	}
	return nil
}

// validateEventFieldMapping 检查参数映射的数量、参数名非空与路径长度。
func validateEventFieldMapping(mapping map[string]string) error {
	if len(mapping) > maxTriggerMappingFields {
		return fmt.Errorf("trigger mapping allows at most %d parameters", maxTriggerMappingFields)
	}
	for name, path := range mapping {
		if name == "" || path == "" || len(path) > maxTriggerMappingPath {
			return fmt.Errorf("trigger mapping path for %q must be 1–%d bytes", name, maxTriggerMappingPath)
		}
	}
	return nil
}

// validatePolicy 检查运行策略；nil 表示没有策略。
func validatePolicy(p *Policy) error {
	if p == nil {
		return nil
	}
	if p.MaxConcurrentRuns < 0 || p.MaxConcurrentRuns > 1000 {
		return fmt.Errorf("policy maxConcurrentRuns must be 0–1000")
	}
	if p.TimeoutMinutes < 0 || p.TimeoutMinutes > maxPolicyTimeoutMinutes {
		return fmt.Errorf("policy timeoutMinutes must be 0–%d", maxPolicyTimeoutMinutes)
	}
	if p.MaxWaitMinutes < 0 || p.MaxWaitMinutes > MaxExternalWaitMinutes {
		return fmt.Errorf("policy maxWaitMinutes must be 0–%d", MaxExternalWaitMinutes)
	}
	if math.IsNaN(p.BudgetUSD) || math.IsInf(p.BudgetUSD, 0) || p.BudgetUSD < 0 || p.BudgetUSD > maxPolicyBudgetUSD {
		return fmt.Errorf("policy budgetUsd must be a finite number within 0–%d", maxPolicyBudgetUSD)
	}
	switch p.WhenBusy {
	case "", "queue", "skip":
		return nil
	}
	return fmt.Errorf("policy whenBusy must be queue or skip")
}

// EventFilters 在精确事件类型和仓库匹配后应用；空字段不限制。
// branch 对 PR 使用目标分支，对 push 使用推送分支。
type EventFilters struct {
	Branch string `json:"branch,omitempty"`
	Label  string `json:"label,omitempty"`
}

func ValidateEventFilters(f *EventFilters) error {
	if f == nil {
		return nil
	}
	if len(f.Branch) > 200 || len(f.Label) > 200 || (f.Branch != "" && !validBaseBranch(f.Branch)) {
		return fmt.Errorf("invalid event branch or label filter")
	}
	return nil
}
