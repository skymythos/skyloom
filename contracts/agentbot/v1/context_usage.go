package agentbotv1

import (
	"encoding/json"
	"slices"
	"time"
)

// ContextUsage 是当前窗口快照，不是累计计费用量。容量为零表示未知。
// 旧明细保留自己的总量和时点，不按新总量重算：当前 120、旧明细 100
// 应显示旧明细的占比及 stale 状态，不能把旧归因伪装成本轮实测。
type ContextUsage struct {
	UsedTokens          int                   `json:"usedTokens"`
	CapacityTokens      int                   `json:"capacityTokens"`
	Estimated           bool                  `json:"estimated"`
	ObservedAt          string                `json:"observedAt,omitempty"`
	Breakdown           []ContextUsageSegment `json:"breakdown,omitempty"`
	BreakdownStatus     string                `json:"breakdownStatus,omitempty"`
	BreakdownReason     string                `json:"breakdownReason,omitempty"`
	BreakdownObservedAt string                `json:"breakdownObservedAt,omitempty"`
	BreakdownUsedTokens int                   `json:"breakdownUsedTokens,omitempty"`
	BreakdownEstimated  bool                  `json:"breakdownEstimated"`
}

type ContextUsageSegment struct {
	Category string `json:"category"`
	Tokens   int    `json:"tokens"`
}

// UnmarshalJSON 兼容已有会话：旧协议没有明细估算字段，其分类来自本地
// 估算，不能把 bool 零值当作实测；新协议明确的 false 原样保留。
func (usage *ContextUsage) UnmarshalJSON(data []byte) error {
	type snapshot ContextUsage
	var value struct {
		snapshot
		BreakdownEstimated *bool `json:"breakdownEstimated"`
	}
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*usage = ContextUsage(value.snapshot)
	usage.BreakdownEstimated = len(usage.Breakdown) > 0
	if value.BreakdownEstimated != nil {
		usage.BreakdownEstimated = *value.BreakdownEstimated
	}
	return nil
}

// ContextUsageCategories 与 Pi 估算和 Claude SDK 分类映射保持一致。
var ContextUsageCategories = []string{
	"system_prompt", "rules", "skills", "agents", "tools", "mcp_tools",
	"messages", "user_messages", "assistant_messages", "tool_results", "summaries", "extension_messages", "other",
}

// ValidContextBreakdown 校验已知且唯一的正整数分段，总和必须等于明细自己的总量。
func ValidContextBreakdown(segments []ContextUsageSegment, used int) bool {
	if len(segments) > len(ContextUsageCategories) {
		return false
	}
	seen, sum := map[string]bool{}, 0
	for _, segment := range segments {
		if seen[segment.Category] || !slices.Contains(ContextUsageCategories, segment.Category) || segment.Tokens <= 0 || segment.Tokens > used-sum {
			return false
		}
		seen[segment.Category] = true
		sum += segment.Tokens
	}
	return len(segments) == 0 || sum == used
}

// ValidContextUsage 接受旧协议的当前分段和新协议显式标记的旧快照。
// 例如 used=120、stale 明细总量=100 合法；available 明细总量=100 不合法。
func ValidContextUsage(usage *ContextUsage) bool {
	if usage == nil || usage.UsedTokens < 0 || usage.CapacityTokens < 0 {
		return false
	}
	return validContextDetailState(usage) && ValidContextBreakdown(usage.Breakdown, contextBreakdownTotal(usage))
}

func validContextDetailState(usage *ContextUsage) bool {
	switch usage.BreakdownStatus {
	case "":
		return true
	case "available":
		return len(usage.Breakdown) > 0 && usage.BreakdownUsedTokens == usage.UsedTokens
	case "stale":
		return len(usage.Breakdown) > 0 && usage.BreakdownUsedTokens > 0
	case "unavailable":
		return len(usage.Breakdown) == 0
	default:
		return false
	}
}

func contextBreakdownTotal(usage *ContextUsage) int {
	if usage.BreakdownStatus == "stale" {
		return usage.BreakdownUsedTokens
	}
	return usage.UsedTokens
}

type contextMetadata struct {
	SchemaVersion   int                   `json:"schemaVersion"`
	Segments        []ContextUsageSegment `json:"segments"`
	Status          string                `json:"status"`
	Reason          string                `json:"reason"`
	ObservedAt      string                `json:"observedAt"`
	UsageObservedAt string                `json:"usageObservedAt"`
	UsedTokens      *int                  `json:"usedTokens"`
	Estimated       *bool                 `json:"estimated"`
}

// ContextUsageFromMeta 将 ACP 总量和来源明细投影为一个可持久化的快照。
// 缺失/无效明细保留总量并明确原因；旧版有效明细默认估算，时间取接收时点。
func ContextUsageFromMeta(used, capacity int, meta map[string]any, receivedAt time.Time) *ContextUsage {
	usage := &ContextUsage{UsedTokens: used, CapacityTokens: capacity, ObservedAt: receivedAt.UTC().Format(time.RFC3339Nano), BreakdownStatus: "unavailable", BreakdownReason: "not_reported"}
	value, ok := meta["fusion/context"]
	if !ok {
		return usage
	}
	encoded, err := json.Marshal(value)
	var detail contextMetadata
	if err != nil || json.Unmarshal(encoded, &detail) != nil || detail.SchemaVersion != 1 {
		usage.BreakdownReason = "invalid"
		return usage
	}
	applyContextMetadata(usage, detail)
	if !ValidContextUsage(usage) {
		usage.Breakdown = nil
		usage.BreakdownStatus, usage.BreakdownReason = "unavailable", "invalid"
		usage.BreakdownObservedAt, usage.BreakdownUsedTokens = "", 0
	}
	return usage
}

func applyContextMetadata(usage *ContextUsage, detail contextMetadata) {
	usage.Breakdown, usage.BreakdownStatus = detail.Segments, detail.Status
	usage.BreakdownReason = detail.Reason
	if !slices.Contains([]string{"pending", "timeout", "error", "unsupported", "empty", "invalid", "not_reported"}, detail.Reason) {
		usage.BreakdownReason = ""
	}
	usage.BreakdownUsedTokens = usage.UsedTokens
	if detail.UsedTokens != nil {
		usage.BreakdownUsedTokens = *detail.UsedTokens
	}
	usage.BreakdownEstimated = detail.Estimated == nil || *detail.Estimated
	usage.BreakdownObservedAt = contextTimestamp(detail.ObservedAt, usage.ObservedAt)
	usage.ObservedAt = contextTimestamp(detail.UsageObservedAt, usage.ObservedAt)
	if detail.Status == "" {
		usage.BreakdownStatus = "available"
		if len(detail.Segments) == 0 {
			usage.BreakdownStatus, usage.BreakdownReason = "unavailable", "empty"
		}
	}
}

func contextTimestamp(value, fallback string) string {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return fallback
	}
	return parsed.UTC().Format(time.RFC3339Nano)
}
