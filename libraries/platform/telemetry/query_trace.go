package observability

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	// DefaultSlowQueryThreshold 是生产环境默认的慢 SQL 告警阈值（200ms）。
	DefaultSlowQueryThreshold = 200 * time.Millisecond
	maxLoggedSQLSummaryBytes  = 240
)

type queryCounterContextKey struct{}

// WithQueryCounter 在 ctx 中注入原子 SQL 计数器，供单测和诊断链路统计请求内执行次数以防 N+1 退化。
func WithQueryCounter(ctx context.Context) (context.Context, *atomic.Int64) {
	counter := &atomic.Int64{}
	return context.WithValue(ctx, queryCounterContextKey{}, counter), counter
}

// QueryCountFromContext 读取当前上下文记录的 SQL 执行次数；未挂载计数器时返回 0。
func QueryCountFromContext(ctx context.Context) int64 {
	if ctx == nil {
		return 0
	}
	counter, _ := ctx.Value(queryCounterContextKey{}).(*atomic.Int64)
	if counter == nil {
		return 0
	}
	return counter.Load()
}

// ResolveSlowQueryThreshold 解析 FUSION_PG_SLOW_QUERY_MS 阈值；设为 "0" 时关闭慢查询日志，未设置时返回默认 200ms。
func ResolveSlowQueryThreshold(lookup func(string) (string, bool)) time.Duration {
	if lookup == nil {
		return DefaultSlowQueryThreshold
	}
	raw, ok := lookup("FUSION_PG_SLOW_QUERY_MS")
	if !ok || strings.TrimSpace(raw) == "" {
		return DefaultSlowQueryThreshold
	}
	ms, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || ms < 0 {
		return DefaultSlowQueryThreshold
	}
	return time.Duration(ms) * time.Millisecond
}

// SanitizeSQLSummary 将 SQL 规整为单行且有长度上限的摘要字符串，绝不包含绑定参数值。
func SanitizeSQLSummary(sql string) string {
	fields := strings.Fields(sql)
	if len(fields) == 0 {
		return ""
	}
	joined := strings.Join(fields, " ")
	if len(joined) <= maxLoggedSQLSummaryBytes {
		return joined
	}
	return joined[:maxLoggedSQLSummaryBytes] + "..."
}

// RecordQueryExecution 更新上下文查询计数并在超过慢查询阈值时记录脱敏告警日志。
func RecordQueryExecution(ctx context.Context, sql string, elapsed time.Duration, err error, slowThreshold time.Duration, logger *slog.Logger) {
	if ctx != nil {
		if counter, ok := ctx.Value(queryCounterContextKey{}).(*atomic.Int64); ok && counter != nil {
			counter.Add(1)
		}
	}
	if slowThreshold <= 0 || elapsed < slowThreshold {
		return
	}
	if logger == nil {
		logger = slog.Default()
	}
	logger.Warn("postgres slow query",
		"duration_ms", elapsed.Milliseconds(),
		"sql", SanitizeSQLSummary(sql),
		"has_error", err != nil,
	)
}
