package managed

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

const managedTracerName = "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"

// ObservabilityStart summarizes initial run metadata published to observabilityrun.Service.
type ObservabilityStart struct {
	WorkspaceID string
	RunID       string
	Domain      Domain
	Title       string
	AgentID     string
	AgentName   string
	Repository  string
	RuntimeID   string
	ModelID     string
}

// ObservabilityProgress summarizes incremental usage and trace linkage reported on turn suspension.
type ObservabilityProgress struct {
	WorkspaceID      string
	RunID            string
	TraceID          string
	InputTokens      uint64
	OutputTokens     uint64
	CacheReadTokens  uint64
	CacheWriteTokens uint64
	Turns            int
	ActiveElapsedMs  int64
}

// ObservabilityFinish summarizes terminal run status and ModelProxy usage for durable telemetry.
type ObservabilityFinish struct {
	WorkspaceID      string
	RunID            string
	Status           string
	TraceID          string
	InputTokens      uint64
	OutputTokens     uint64
	CacheReadTokens  uint64
	CacheWriteTokens uint64
	Turns            int
	ActiveElapsedMs  int64
	EndedAt          time.Time
}

// ObservabilityRecorder integrates managed execution with GreptimeDB / observabilityrun.Service.
type ObservabilityRecorder interface {
	EnsureRun(ctx context.Context, req ObservabilityStart) error
	UpdateTrace(ctx context.Context, workspaceID, runID, traceID string, partial bool) error
	RecordProgress(ctx context.Context, req ObservabilityProgress) error
	FinishRun(ctx context.Context, req ObservabilityFinish) error
}

// FormatTraceParent encodes a SpanContext into W3C traceparent format for park/resume persistence.
func FormatTraceParent(sc trace.SpanContext) string {
	if !sc.IsValid() {
		return ""
	}
	flags := byte(0)
	if sc.IsSampled() {
		flags = 1
	}
	return fmt.Sprintf("00-%s-%s-%02x", sc.TraceID().String(), sc.SpanID().String(), flags)
}

// ParseTraceParent decodes a W3C traceparent string back into a remote OTel SpanContext for SpanLink creation.
func ParseTraceParent(raw string) (trace.SpanContext, bool) {
	parts := strings.Split(strings.TrimSpace(raw), "-")
	if len(parts) < 4 {
		return trace.SpanContext{}, false
	}
	traceID, err := trace.TraceIDFromHex(parts[1])
	if err != nil {
		return trace.SpanContext{}, false
	}
	spanID, err := trace.SpanIDFromHex(parts[2])
	if err != nil {
		return trace.SpanContext{}, false
	}
	var flags trace.TraceFlags
	if flagBytes, err := hex.DecodeString(parts[3]); err == nil && len(flagBytes) == 1 {
		flags = trace.TraceFlags(flagBytes[0])
	}
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    traceID,
		SpanID:     spanID,
		TraceFlags: flags,
		Remote:     true,
	})
	return sc, sc.IsValid()
}

func (o *Orchestrator) tracer() trace.Tracer {
	if o != nil && o.cfg.Tracer != nil {
		return o.cfg.Tracer
	}
	return otel.Tracer(managedTracerName)
}

func (o *Orchestrator) startRunObservability(ctx context.Context, rec RunRecord, spec RunSpec) (context.Context, func(RunState, RunResult, error)) {
	tracer := o.tracer()
	var opts []trace.SpanStartOption
	opts = append(opts, trace.WithAttributes(
		attribute.String("fusion.workspace_id", rec.WorkspaceID),
		attribute.String("fusion.run_id", rec.RunID),
		attribute.String("fusion.domain", string(rec.Domain)),
		attribute.String("fusion.cluster_id", rec.ClusterID),
	))
	if prevSC, ok := ParseTraceParent(rec.Result.TraceParent); ok {
		opts = append(opts, trace.WithLinks(trace.Link{SpanContext: prevSC}))
	}
	spanCtx, span := tracer.Start(ctx, "managed.run", opts...)

	if o.cfg.Observability != nil {
		startMeta := buildObservabilityStart(rec, spec)
		if err := o.cfg.Observability.EnsureRun(spanCtx, startMeta); err == nil && span.SpanContext().IsValid() {
			_ = o.cfg.Observability.UpdateTrace(spanCtx, rec.WorkspaceID, rec.RunID, span.SpanContext().TraceID().String(), true)
		}
	}

	return spanCtx, func(state RunState, res RunResult, runErr error) {
		o.finishRunObservability(context.WithoutCancel(spanCtx), rec, span, state, res, runErr)
	}
}

func (o *Orchestrator) finishRunObservability(
	finishCtx context.Context,
	rec RunRecord,
	span trace.Span,
	state RunState,
	res RunResult,
	runErr error,
) {
	defer span.End()
	usage := sumRunModelUsage(res)
	traceID := spanTraceID(span)
	if state == StateWaiting {
		o.reportWaitingObservability(finishCtx, rec, span, traceID, usage, res.TurnCount)
		return
	}
	span.SetAttributes(
		attribute.Int64("fusion.input_tokens", int64(min(usage.InputTokens, 1<<62))),
		attribute.Int64("fusion.output_tokens", int64(min(usage.OutputTokens, 1<<62))),
		attribute.Int64("fusion.cache_read_tokens", int64(min(usage.CacheReadTokens, 1<<62))),
		attribute.Int64("fusion.cache_write_tokens", int64(min(usage.CacheWriteTokens, 1<<62))),
	)
	if runErr != nil {
		span.RecordError(runErr)
		span.SetStatus(codes.Error, runErr.Error())
	}
	if o.cfg.Observability == nil || !state.Terminal() {
		return
	}
	_ = o.cfg.Observability.UpdateTrace(finishCtx, rec.WorkspaceID, rec.RunID, traceID, false)
	_ = o.cfg.Observability.FinishRun(finishCtx, ObservabilityFinish{
		WorkspaceID: rec.WorkspaceID, RunID: rec.RunID, Status: string(state),
		TraceID: traceID, InputTokens: usage.InputTokens, OutputTokens: usage.OutputTokens,
		CacheReadTokens: usage.CacheReadTokens, CacheWriteTokens: usage.CacheWriteTokens,
		Turns: res.TurnCount, ActiveElapsedMs: rec.ActiveElapsedMs, EndedAt: time.Now().UTC(),
	})
}

func spanTraceID(span trace.Span) string {
	if span.SpanContext().IsValid() {
		return span.SpanContext().TraceID().String()
	}
	return ""
}

func (o *Orchestrator) reportWaitingObservability(
	finishCtx context.Context,
	rec RunRecord,
	span trace.Span,
	traceID string,
	usage ModelUsage,
	turns int,
) {
	if tp := FormatTraceParent(span.SpanContext()); tp != "" {
		_ = o.cfg.Store.SaveTraceParent(finishCtx, rec.WorkspaceID, rec.RunID, rec.WriterEpoch, tp)
	}
	if o.cfg.Observability == nil {
		return
	}
	_ = o.cfg.Observability.RecordProgress(finishCtx, ObservabilityProgress{
		WorkspaceID: rec.WorkspaceID, RunID: rec.RunID, TraceID: traceID,
		InputTokens: usage.InputTokens, OutputTokens: usage.OutputTokens,
		CacheReadTokens: usage.CacheReadTokens, CacheWriteTokens: usage.CacheWriteTokens,
		Turns: turns, ActiveElapsedMs: rec.ActiveElapsedMs,
	})
}

func buildObservabilityStart(rec RunRecord, spec RunSpec) ObservabilityStart {
	var runtimeID, modelID, repo string
	if len(spec.Nodes) > 0 {
		runtimeID = spec.Nodes[0].RuntimeID
		modelID = spec.Nodes[0].Model.ModelID
	}
	if spec.Git != nil {
		repo = spec.Git.RepositoryURL
	}
	return ObservabilityStart{
		WorkspaceID: rec.WorkspaceID, RunID: rec.RunID, Domain: rec.Domain,
		Title: spec.Title, AgentID: spec.AgentID, AgentName: spec.AgentName,
		Repository: repo, RuntimeID: runtimeID, ModelID: modelID,
	}
}

func sumRunModelUsage(res RunResult) ModelUsage {
	var total ModelUsage
	for _, nr := range res.Nodes {
		total.InputTokens += nr.Usage.InputTokens
		total.OutputTokens += nr.Usage.OutputTokens
		total.CacheReadTokens += nr.Usage.CacheReadTokens
		total.CacheWriteTokens += nr.Usage.CacheWriteTokens
	}
	return total
}

type managedMetrics struct {
	sandboxProvisionMs metric.Float64Histogram
	nodeDurationMs     metric.Float64Histogram
	blobPutMs          metric.Float64Histogram
	leaseLost          metric.Int64Counter
}

func newManagedMetrics(meter metric.Meter) *managedMetrics {
	if meter == nil {
		meter = otel.Meter(managedTracerName)
	}
	sbHist, _ := meter.Float64Histogram("fusion.managed.sandbox.provision.duration_ms", metric.WithUnit("ms"))
	nodeHist, _ := meter.Float64Histogram("fusion.managed.node.duration_ms", metric.WithUnit("ms"))
	blobHist, _ := meter.Float64Histogram("fusion.managed.blob.put.duration_ms", metric.WithUnit("ms"))
	leaseCtr, _ := meter.Int64Counter("fusion.managed.lease.lost", metric.WithUnit("{loss}"))
	return &managedMetrics{
		sandboxProvisionMs: sbHist,
		nodeDurationMs:     nodeHist,
		blobPutMs:          blobHist,
		leaseLost:          leaseCtr,
	}
}

func (m *managedMetrics) recordSandboxProvision(ctx context.Context, dur time.Duration, clusterID string, coldStart, ok bool) {
	if m == nil || m.sandboxProvisionMs == nil {
		return
	}
	m.sandboxProvisionMs.Record(ctx, float64(dur.Microseconds())/1000.0, metric.WithAttributes(
		attribute.String("fusion.cluster_id", clusterID),
		attribute.Bool("fusion.sandbox_cold_start", coldStart),
		attribute.Bool("fusion.ok", ok),
	))
}

func (m *managedMetrics) recordNodeDuration(ctx context.Context, dur time.Duration, domain Domain, state string) {
	if m == nil || m.nodeDurationMs == nil {
		return
	}
	m.nodeDurationMs.Record(ctx, float64(dur.Microseconds())/1000.0, metric.WithAttributes(
		attribute.String("fusion.domain", string(domain)),
		attribute.String("fusion.node_state", state),
	))
}

func (m *managedMetrics) recordBlobPut(ctx context.Context, dur time.Duration, ok bool) {
	if m == nil || m.blobPutMs == nil {
		return
	}
	m.blobPutMs.Record(ctx, float64(dur.Microseconds())/1000.0, metric.WithAttributes(
		attribute.Bool("fusion.ok", ok),
	))
}

func (m *managedMetrics) recordLeaseLost(ctx context.Context, rec RunRecord) {
	if m == nil || m.leaseLost == nil {
		return
	}
	m.leaseLost.Add(ctx, 1, metric.WithAttributes(
		attribute.String("fusion.workspace_id", rec.WorkspaceID),
		attribute.String("fusion.domain", string(rec.Domain)),
	))
}

func (o *Orchestrator) startSandboxProvisionSpan(ctx context.Context, clusterID string, currentIncarnation int) (context.Context, func(sandboxID string, inc int, newCreated bool, err error)) {
	started := time.Now()
	spanCtx, span := o.tracer().Start(ctx, "managed.sandbox.provision", trace.WithAttributes(
		attribute.String("fusion.cluster_id", clusterID),
		attribute.Int("fusion.sandbox_incarnation", currentIncarnation),
	))
	return spanCtx, func(sandboxID string, inc int, newCreated bool, err error) {
		dur := time.Since(started)
		span.SetAttributes(
			attribute.String("fusion.sandbox_id", sandboxID),
			attribute.Int("fusion.sandbox_incarnation", inc),
			attribute.Bool("fusion.sandbox_cold_start", newCreated),
		)
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
		o.metrics.recordSandboxProvision(ctx, dur, clusterID, newCreated, err == nil)
	}
}

func (o *Orchestrator) runObservedNode(
	ctx context.Context,
	domain Domain,
	node NodeSpec,
	fn func(context.Context) (NodeResult, error),
) (NodeResult, error) {
	started := time.Now()
	spanCtx, span := o.tracer().Start(ctx, "managed.node", trace.WithAttributes(
		attribute.String("fusion.node_id", node.ID),
		attribute.String("fusion.runtime_id", node.RuntimeID),
	))
	nr, err := fn(spanCtx)
	dur := time.Since(started)
	state := nr.State
	if err != nil {
		state = string(StateFailed)
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	} else if state == "" {
		state = string(StateCompleted)
	}
	span.SetAttributes(
		attribute.String("fusion.node_state", state),
		attribute.Int64("fusion.input_tokens", int64(min(nr.Usage.InputTokens, 1<<62))),
		attribute.Int64("fusion.output_tokens", int64(min(nr.Usage.OutputTokens, 1<<62))),
	)
	span.End()
	o.metrics.recordNodeDuration(ctx, dur, domain, state)
	return nr, err
}

func wrapObservedBlobSink(sink transcriptstore.BlobSink, metrics *managedMetrics) transcriptstore.BlobSink {
	if sink == nil || metrics == nil {
		return sink
	}
	if existing, ok := sink.(*observedBlobSink); ok {
		return existing
	}
	if existingPresign, ok := sink.(*observedPresignBlobSink); ok {
		return existingPresign
	}
	obs := &observedBlobSink{inner: sink, metrics: metrics}
	if presign, ok := sink.(presignPutSink); ok {
		return &observedPresignBlobSink{observedBlobSink: obs, presign: presign}
	}
	return obs
}

type observedBlobSink struct {
	inner   transcriptstore.BlobSink
	metrics *managedMetrics
}

func (s *observedBlobSink) PutSegment(ctx context.Context, objectKey string, body []byte) error {
	started := time.Now()
	err := s.inner.PutSegment(ctx, objectKey, body)
	s.metrics.recordBlobPut(ctx, time.Since(started), err == nil)
	return err
}

func (s *observedBlobSink) GetSegment(ctx context.Context, objectKey string) (io.ReadCloser, error) {
	return s.inner.GetSegment(ctx, objectKey)
}

func (s *observedBlobSink) HeadObject(ctx context.Context, objectKey string) (int64, bool, error) {
	return s.inner.HeadObject(ctx, objectKey)
}

type observedPresignBlobSink struct {
	*observedBlobSink
	presign presignPutSink
}

func (s *observedPresignBlobSink) PresignArtifactPut(ctx context.Context, objectKey string, contentLength int64, ttl time.Duration) (string, error) {
	return s.presign.PresignArtifactPut(ctx, objectKey, contentLength, ttl)
}
