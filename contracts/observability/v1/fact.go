// Package observationv1 定义跨执行场景的计量事实，不包含 Runtime 协议和存储实现。
package observationv1

import (
	"errors"
	"strings"
	"time"
)

// Fact 的身份和时间在源 journal 提交时固定；重传不能生成新身份。
// usage 只代表一次调用，timing 记录累计有效耗时，不能作为调用用量再次相加。
type Fact struct {
	ID                 string    `json:"id"`
	WorkspaceID        string    `json:"workspaceId"`
	ExecutionID        string    `json:"executionId"`
	Kind               string    `json:"kind"`
	NodeID             string    `json:"nodeId,omitempty"`
	AgentID            string    `json:"agentId,omitempty"`
	AttemptID          string    `json:"attemptId,omitempty"`
	ModelID            string    `json:"modelId,omitempty"`
	ProviderID         string    `json:"providerId,omitempty"`
	At                 time.Time `json:"at"`
	InputTokens        int64     `json:"inputTokens"`
	UnclassifiedTokens int64     `json:"unclassifiedTokens"`
	OutputTokens       int64     `json:"outputTokens"`
	ReasoningTokens    int64     `json:"reasoningTokens"`
	CacheReadTokens    int64     `json:"cacheReadTokens"`
	CacheWriteTokens   int64     `json:"cacheWriteTokens"`
	CostMicros         int64     `json:"costMicros"`
	CostKnown          bool      `json:"costKnown"`
	UsageKnown         bool      `json:"usageKnown"`
	CostSource         string    `json:"costSource,omitempty"`
	PriceReleaseID     string    `json:"priceReleaseId,omitempty"`
	Quantity           int64     `json:"quantity"`
	ActiveMillis       int64     `json:"activeMillis"`
	Complete           bool      `json:"complete"`
	Generation         uint64    `json:"generation"`
	Sequence           uint64    `json:"sequence"`
}

// Validate 拒绝没有稳定归属、非法金额和不支持种类的事实。
func (f Fact) Validate() error {
	for _, value := range []string{f.ID, f.WorkspaceID, f.ExecutionID} {
		if strings.TrimSpace(value) == "" || len(value) > 4096 || strings.ContainsAny(value, "\x00\r\n") {
			return errors.New("invalid observation identity")
		}
	}
	switch f.Kind {
	case "usage", "legacy_usage", "fallback_usage", "cost_total", "timing", "seal", "tool", "turn", "legacy_tool", "legacy_turn", "baseline_usage":
	default:
		return errors.New("invalid observation kind")
	}
	if f.At.IsZero() {
		return errors.New("invalid observation kind or timestamp")
	}
	for _, value := range []int64{f.InputTokens, f.OutputTokens, f.UnclassifiedTokens, f.ReasoningTokens, f.CacheReadTokens, f.CacheWriteTokens, f.CostMicros, f.ActiveMillis, f.Quantity} {
		if value < 0 {
			return errors.New("negative observation amount")
		}
	}
	return nil
}
