package observability

import (
	"strconv"
	"strings"
)

// ContextSnapshot 是一次模型调用或一轮结束时的上下文窗口占用；
// Breakdown 为空表示运行时只报告了总量。
type ContextSnapshot struct {
	UsedTokens, CapacityTokens int64
	Breakdown                  []ContextSegment
}

type ContextSegment struct {
	Category string
	Tokens   int64
}

const (
	contextUsedAttribute      = "fusion.context.used_tokens"
	contextCapacityAttribute  = "fusion.context.capacity_tokens"
	contextBreakdownAttribute = "fusion.context.breakdown"
)

// contextAttributes 将分项编码为 "category:tokens,..."：OTel 属性只接受标量，
// 单个属性也让持久化后端的列白名单保持固定。
func contextAttributes(snapshot *ContextSnapshot) map[string]string {
	if snapshot == nil || snapshot.UsedTokens < 0 {
		return nil
	}
	attributes := map[string]string{contextUsedAttribute: strconv.FormatInt(snapshot.UsedTokens, 10)}
	if snapshot.CapacityTokens > 0 {
		attributes[contextCapacityAttribute] = strconv.FormatInt(snapshot.CapacityTokens, 10)
	}
	if len(snapshot.Breakdown) > 0 {
		parts := make([]string, 0, len(snapshot.Breakdown))
		for _, segment := range snapshot.Breakdown {
			parts = append(parts, segment.Category+":"+strconv.FormatInt(segment.Tokens, 10))
		}
		attributes[contextBreakdownAttribute] = strings.Join(parts, ",")
	}
	return attributes
}
