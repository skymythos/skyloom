package command

import (
	"context"
	"log/slog"
	"time"

	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"github.com/jackc/pgx/v5"
)

type gatewayQuerySpanKey struct{}

type gatewayQuerySpan struct {
	sql   string
	start time.Time
}

type gatewaySlowQueryTracer struct {
	threshold time.Duration
	now       func() time.Time
	logger    *slog.Logger
}

func newGatewayQueryTracer(lookup func(string) (string, bool)) pgx.QueryTracer {
	return &gatewaySlowQueryTracer{
		threshold: observability.ResolveSlowQueryThreshold(lookup),
		now:       time.Now,
		logger:    slog.Default(),
	}
}

func (t *gatewaySlowQueryTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, gatewayQuerySpanKey{}, gatewayQuerySpan{sql: data.SQL, start: t.now()})
}

func (t *gatewaySlowQueryTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	span, ok := ctx.Value(gatewayQuerySpanKey{}).(gatewayQuerySpan)
	if !ok {
		return
	}
	observability.RecordQueryExecution(ctx, span.sql, t.now().Sub(span.start), data.Err, t.threshold, t.logger)
}
