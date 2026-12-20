// Package engine 实现 Fusion 原生分层记忆的核心引擎：3 层 Base Share 隔离、安全防线、召回装配与异步巩固沉淀。
package engine

import (
	"context"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

type metrics struct {
	recallTotal    metric.Int64Counter
	recallNoMatch  metric.Int64Counter
	cacheHits      metric.Int64Counter
	guardBlocked   metric.Int64Counter
	compactTotal   metric.Int64Counter
	recallDuration metric.Float64Histogram
}

func newMetrics() *metrics {
	meter := otel.Meter("fusion.memory.engine")
	recallTotal, _ := meter.Int64Counter("fusion_memory_recall_total")
	recallNoMatch, _ := meter.Int64Counter("fusion_memory_no_recall_total")
	cacheHits, _ := meter.Int64Counter("fusion_memory_l0_cache_hits_total")
	guardBlocked, _ := meter.Int64Counter("fusion_memory_guard_blocked_total")
	compactTotal, _ := meter.Int64Counter("fusion_memory_compaction_total")
	recallDuration, _ := meter.Float64Histogram("fusion_memory_recall_duration_ms")
	return &metrics{
		recallTotal:    recallTotal,
		recallNoMatch:  recallNoMatch,
		cacheHits:      cacheHits,
		guardBlocked:   guardBlocked,
		compactTotal:   compactTotal,
		recallDuration: recallDuration,
	}
}

func (m *metrics) observeRecall(ctx context.Context, kind string, elapsed time.Duration, hitCount int) {
	if m == nil {
		return
	}
	attr := metric.WithAttributes(attribute.String("kind", kind))
	m.recallTotal.Add(ctx, 1, attr)
	if hitCount == 0 {
		m.recallNoMatch.Add(ctx, 1, attr)
	}
	m.recallDuration.Record(ctx, float64(elapsed.Milliseconds()), attr)
}

func (m *metrics) observeCacheHit(ctx context.Context, kind string) {
	if m != nil {
		m.cacheHits.Add(ctx, 1, metric.WithAttributes(attribute.String("kind", kind)))
	}
}

func (m *metrics) observeGuardBlock(ctx context.Context, reason string) {
	if m != nil {
		m.guardBlocked.Add(ctx, 1, metric.WithAttributes(attribute.String("reason", reason)))
	}
}

func (m *metrics) observeCompaction(ctx context.Context, kind, status string) {
	if m != nil {
		m.compactTotal.Add(ctx, 1, metric.WithAttributes(
			attribute.String("kind", kind),
			attribute.String("status", status),
		))
	}
}
