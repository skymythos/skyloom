package observability

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"

	"go.opentelemetry.io/contrib/exporters/autoexport"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

const instrumentationName = "github.com/SkyMythos-ai/fusion-harness/libraries/telemetry"

type Recorder interface {
	Record(context.Context, SnapshotView, EventView)
}

// NewRecorder 使用调用方提供的 OTel provider 创建元数据 recorder，适用于已有 provider 的运行时。
// 调用方负责 provider 的刷新与关闭；默认不采集消息正文。
func NewRecorder(tracer trace.Tracer, meter metric.Meter) (Recorder, error) {
	return newOTelRecorder(tracer, meter)
}

type OTelConfig struct {
	Enabled        bool
	ServiceName    string
	ServiceVersion string
	CaptureContent bool
	WorkloadKind   string
	WorkloadID     string
	RunID          string
}

type OTelRuntime struct {
	Recorder Recorder
	shutdown func(context.Context) error
}

func (runtime *OTelRuntime) Shutdown(ctx context.Context) error {
	if runtime == nil || runtime.shutdown == nil {
		return nil
	}
	return runtime.shutdown(ctx)
}

// OTelEnabledFromEnvironment keeps local tests and commands no-op unless an
// exporter is explicitly configured. Once enabled, the official autoexport
// package owns all standard OTEL_* selector, endpoint, protocol and header
// semantics.
func OTelEnabledFromEnvironment(lookup func(string) (string, bool)) bool {
	if value, _ := lookup("OTEL_SDK_DISABLED"); strings.EqualFold(strings.TrimSpace(value), "true") {
		return false
	}
	for _, name := range []string{"OTEL_EXPORTER_OTLP_ENDPOINT", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "OTEL_EXPORTER_OTLP_METRICS_ENDPOINT", "OTEL_EXPORTER_OTLP_LOGS_ENDPOINT", "OTEL_TRACES_EXPORTER", "OTEL_METRICS_EXPORTER", "OTEL_LOGS_EXPORTER"} {
		if value, _ := lookup(name); strings.TrimSpace(value) != "" && !strings.EqualFold(strings.TrimSpace(value), "none") {
			return true
		}
	}
	return false
}

func NewOTelRuntime(ctx context.Context, config OTelConfig) (*OTelRuntime, error) {
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	if !config.Enabled {
		return &OTelRuntime{Recorder: noopRecorder{}, shutdown: func(context.Context) error { return nil }}, nil
	}
	serviceName := strings.TrimSpace(config.ServiceName)
	if serviceName == "" {
		serviceName = "fusion-runner-controller"
	}
	res, err := resource.New(ctx,
		resource.WithFromEnv(),
		resource.WithTelemetrySDK(),
		resource.WithProcess(),
		resource.WithHost(),
		resource.WithAttributes(
			attribute.String("service.name", serviceName),
			attribute.String("service.version", strings.TrimSpace(config.ServiceVersion)),
		),
	)
	if err != nil && !errors.Is(err, resource.ErrPartialResource) {
		return nil, err
	}
	spanExporter, err := autoexport.NewSpanExporter(ctx)
	if err != nil {
		return nil, err
	}
	metricReader, err := autoexport.NewMetricReader(ctx)
	if err != nil {
		_ = spanExporter.Shutdown(ctx)
		return nil, err
	}
	tracerProvider := sdktrace.NewTracerProvider(sdktrace.WithResource(res), sdktrace.WithBatcher(spanExporter))
	meterProvider := sdkmetric.NewMeterProvider(sdkmetric.WithResource(res), sdkmetric.WithReader(metricReader))
	var loggerProvider *sdklog.LoggerProvider
	var contentLogger otellog.Logger
	if config.CaptureContent {
		logExporter, logErr := autoexport.NewLogExporter(ctx)
		if logErr != nil {
			_ = errors.Join(metricReader.Shutdown(ctx), spanExporter.Shutdown(ctx))
			return nil, logErr
		}
		loggerProvider = sdklog.NewLoggerProvider(sdklog.WithResource(res), sdklog.WithProcessor(sdklog.NewBatchProcessor(logExporter)))
		contentLogger = loggerProvider.Logger(instrumentationName + "/content")
	}
	otel.SetTracerProvider(tracerProvider)
	otel.SetMeterProvider(meterProvider)
	recorder, err := newOTelRecorder(tracerProvider.Tracer(instrumentationName), meterProvider.Meter(instrumentationName))
	if err != nil {
		shutdownErr := errors.Join(meterProvider.Shutdown(ctx), tracerProvider.Shutdown(ctx))
		if loggerProvider != nil {
			shutdownErr = errors.Join(shutdownErr, loggerProvider.Shutdown(ctx))
		}
		_ = shutdownErr
		return nil, err
	}
	recorder.contentLogger = contentLogger
	recorder.captureContent = config.CaptureContent
	recorder.workloadKind = strings.TrimSpace(config.WorkloadKind)
	recorder.workloadID = strings.TrimSpace(config.WorkloadID)
	recorder.runID = strings.TrimSpace(config.RunID)
	return &OTelRuntime{Recorder: recorder, shutdown: func(shutdownCtx context.Context) error {
		shutdownErr := errors.Join(meterProvider.Shutdown(shutdownCtx), tracerProvider.Shutdown(shutdownCtx))
		if loggerProvider != nil {
			shutdownErr = errors.Join(shutdownErr, loggerProvider.Shutdown(shutdownCtx))
		}
		return shutdownErr
	}}, nil
}

type noopRecorder struct{}

func (noopRecorder) Record(context.Context, SnapshotView, EventView) {}

type activeSpan struct {
	ctx   context.Context
	span  trace.Span
	start time.Time
}

type otelRecorder struct {
	mu                              sync.Mutex
	tracer                          trace.Tracer
	tasks                           map[string]activeSpan
	worknodes                       map[string]activeSpan
	sessions                        map[string]activeSpan
	turns                           map[string]activeSpan
	tools                           map[string]activeSpan
	unitGates                       map[string]activeSpan
	tokens                          metric.Int64Counter
	toolCalls                       metric.Int64Counter
	turnsCount                      metric.Int64Counter
	durationsMS                     metric.Int64Histogram
	contentLogger                   otellog.Logger
	captureContent                  bool
	contextSummaryTokens            map[string]int64
	workloadKind, workloadID, runID string
}

func newOTelRecorder(tracer trace.Tracer, meter metric.Meter) (*otelRecorder, error) {
	tokens, err := meter.Int64Counter("fusion.agent.tokens", metric.WithUnit("{token}"), metric.WithDescription("Agent model token usage"))
	if err != nil {
		return nil, err
	}
	toolCalls, err := meter.Int64Counter("fusion.agent.tool.calls", metric.WithUnit("{call}"))
	if err != nil {
		return nil, err
	}
	turns, err := meter.Int64Counter("fusion.agent.turns", metric.WithUnit("{turn}"))
	if err != nil {
		return nil, err
	}
	durations, err := meter.Int64Histogram("fusion.execution.duration", metric.WithUnit("ms"))
	if err != nil {
		return nil, err
	}
	return &otelRecorder{tracer: tracer, tasks: map[string]activeSpan{}, worknodes: map[string]activeSpan{}, sessions: map[string]activeSpan{}, turns: map[string]activeSpan{}, tools: map[string]activeSpan{}, unitGates: map[string]activeSpan{}, contextSummaryTokens: map[string]int64{}, tokens: tokens, toolCalls: toolCalls, turnsCount: turns, durationsMS: durations}, nil
}

func (recorder *otelRecorder) Record(ctx context.Context, snapshot SnapshotView, event EventView) {
	if !recordedEventType(event.Type) || snapshot.TaskID == "" {
		return
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if event.At.IsZero() {
		event.At = time.Now().UTC()
	}
	if (event.Type == "task.completed" || event.Type == "task.failed") && !recorder.taskActive(snapshot.TaskID) {
		return
	}
	task := recorder.ensureTask(ctx, snapshot, event)
	base := recorder.baseAttributes(snapshot, event)
	if event.ModelCallID != "" {
		base = append(base, attribute.String("fusion.gen_ai.call_id", event.ModelCallID))
	}
	stageKey := spanKey(snapshot.TaskID, event.WorkNodeID, strconv.Itoa(max(event.Attempt, 1)))
	sessionKey := spanKey(snapshot.TaskID, event.SessionID)
	turnKey := spanKey(snapshot.TaskID, event.SessionID, "turn")
	toolKey := spanKey(snapshot.TaskID, event.ToolCallID)
	gateKey := spanKey(snapshot.TaskID, event.WorkNodeID, strconv.Itoa(max(event.Attempt, 1)), "unit-gate")

	switch event.Type {
	case "observation.content", "session.user_message", "session.assistant_message":
		contentContext := task.ctx
		if turn, active := recorder.turns[turnKey]; active {
			contentContext = turn.ctx
		}
		recorder.recordContent(contentContext, snapshot, event, base)
	case "stage.attempt.started":
		recorder.worknodes[stageKey] = recorder.start(task.ctx, "stage.attempt", event.At, base)
	case "stage.attempt.completed", "stage.attempt.failed":
		recorder.end(recorder.worknodes, stageKey, event, "stage")
	case "session.started":
		parent := recorder.parent(recorder.worknodes, stageKey, task)
		recorder.sessions[sessionKey] = recorder.start(parent.ctx, "agent.session", event.At, base)
	case "session.completed", "session.failed":
		recorder.end(recorder.sessions, sessionKey, event, "session")
	case "session.turn.started":
		parent := recorder.parent(recorder.sessions, sessionKey, recorder.parent(recorder.worknodes, stageKey, task))
		recorder.turns[turnKey] = recorder.start(parent.ctx, "agent.turn", event.At, base)
	case "session.turn.completed", "session.turn.failed":
		if _, exists := recorder.turns[turnKey]; !exists {
			parent := recorder.parent(recorder.sessions, sessionKey, recorder.parent(recorder.worknodes, stageKey, task))
			recorder.turns[turnKey] = recorder.start(parent.ctx, "agent.turn", event.At, base)
		}
		recorder.end(recorder.turns, turnKey, event, "turn")
		delete(recorder.contextSummaryTokens, turnKey)
		recorder.turnsCount.Add(ctx, 1, metric.WithAttributes(metricAttributes(base)...))
	case "session.tool.started":
		parent := recorder.parent(recorder.turns, turnKey, recorder.parent(recorder.sessions, sessionKey, task))
		recorder.tools[toolKey] = recorder.start(parent.ctx, "tool.call", event.At, base)
		recorder.recordContent(recorder.tools[toolKey].ctx, snapshot, event, base)
	case "session.tool.completed", "session.tool.failed":
		if _, exists := recorder.tools[toolKey]; !exists {
			parent := recorder.parent(recorder.turns, turnKey, recorder.parent(recorder.sessions, sessionKey, task))
			recorder.tools[toolKey] = recorder.start(parent.ctx, "tool.call", event.At, base)
		}
		recorder.recordContent(recorder.tools[toolKey].ctx, snapshot, event, base)
		recorder.end(recorder.tools, toolKey, event, "tool")
		recorder.toolCalls.Add(ctx, 1, metric.WithAttributes(metricAttributes(base)...))
	case "unit_gate.started":
		parent := recorder.parent(recorder.worknodes, stageKey, task)
		recorder.unitGates[gateKey] = recorder.start(parent.ctx, "unit.gate", event.At, base)
	case "unit_gate.completed", "unit_gate.failed":
		recorder.end(recorder.unitGates, gateKey, event, "unit_gate")
	case "session.usage":
		parent := recorder.parent(recorder.turns, turnKey, recorder.parent(recorder.sessions, sessionKey, task))
		usage := append(usageAttributes(event), attribute.String("fusion.timing.status", modelTimingStatus(event.ModelCallStartedAt, event.At)))
		for key, value := range contextAttributes(event.Context) {
			usage = append(usage, attribute.String(key, value))
		}
		startedAt := event.ModelCallStartedAt
		if startedAt.IsZero() || startedAt.After(event.At) {
			startedAt = event.At
		}
		recorder.recordContextCompaction(turnKey, event)
		_, span := recorder.tracer.Start(parent.ctx, "llm.call", trace.WithTimestamp(startedAt), trace.WithAttributes(append(base, usage...)...))
		if strings.TrimSpace(event.Summary) == "failed" {
			span.SetStatus(codes.Error, "model call failed")
		} else {
			span.SetStatus(codes.Ok, "")
		}
		span.End(trace.WithTimestamp(event.At))
		recorder.recordTokens(ctx, base, event)
	case "session.context.updated":
		turn, active := recorder.turns[turnKey]
		attributes := contextAttributes(event.Context)
		if !active || attributes == nil {
			break
		}
		recorder.recordContextCompaction(turnKey, event)
		// 已导出的 Span 属性无法删除；空值覆盖同一 Turn 先前快照中本次缺失的字段。
		for _, key := range []string{contextUsedAttribute, contextCapacityAttribute, contextBreakdownAttribute} {
			turn.span.SetAttributes(attribute.String(key, attributes[key]))
		}
	case "task.completed", "task.failed":
		task.span.SetAttributes(attribute.String("fusion.task.status", snapshot.Status))
		if strings.HasSuffix(event.Type, ".failed") {
			task.span.SetStatus(codes.Error, failureCategory(event.Summary))
		} else {
			task.span.SetStatus(codes.Ok, "")
		}
		task.span.End(trace.WithTimestamp(event.At))
		delete(recorder.tasks, snapshot.TaskID)
	}
}

// recordContextCompaction 把运行时上下文分项中 summaries token 的增长写成
// agent.turn 的 span event。只有在 runtime 明确报告了压缩摘要时才产生，页面
// 无需再依赖 used token 降幅推断。
func (recorder *otelRecorder) recordContextCompaction(turnKey string, event EventView) {
	if event.Context == nil {
		return
	}
	summaryTokens := int64(0)
	for _, segment := range event.Context.Breakdown {
		if segment.Category == "summaries" {
			summaryTokens += segment.Tokens
		}
	}
	previous, seen := recorder.contextSummaryTokens[turnKey]
	recorder.contextSummaryTokens[turnKey] = summaryTokens
	if !seen || summaryTokens <= previous {
		return
	}
	turn, active := recorder.turns[turnKey]
	if !active {
		return
	}
	turn.span.AddEvent("context.compacted",
		trace.WithTimestamp(event.At),
		trace.WithAttributes(
			attribute.Int64("fusion.context.delta_tokens", summaryTokens-previous),
			attribute.Int64("fusion.context.summary_tokens", summaryTokens),
		),
	)
}

func (recorder *otelRecorder) taskActive(taskID string) bool {
	_, ok := recorder.tasks[taskID]
	return ok
}

func recordedEventType(eventType string) bool {
	switch eventType {
	case "stage.attempt.started", "stage.attempt.completed", "stage.attempt.failed",
		"session.started", "session.completed", "session.failed",
		"observation.content", "session.user_message", "session.assistant_message",
		"session.turn.started", "session.turn.completed", "session.turn.failed",
		"session.tool.started", "session.tool.completed", "session.tool.failed",
		"session.usage", "session.context.updated", "unit_gate.started", "unit_gate.completed", "unit_gate.failed",
		"task.completed", "task.failed":
		return true
	default:
		return false
	}
}

func (recorder *otelRecorder) recordContent(ctx context.Context, snapshot SnapshotView, event EventView, base []attribute.KeyValue) {
	if !recorder.captureContent || recorder.contentLogger == nil {
		return
	}
	// Legacy Runner transcript events may bypass ContentCapture. Apply the same
	// bounded baseline sanitizer at the final content-log boundary as defense in
	// depth; explicit per-run secrets are already handled by ContentCapture.
	event = SanitizeContentEvent(event)
	role, source := contentIdentity(event)
	if role == "" || source == "" || event.Message == "" {
		return
	}
	size := event.ContentSize
	if size <= 0 {
		size = int64(len(event.Message))
	}
	contentType := strings.TrimSpace(event.ContentType)
	if contentType == "" {
		contentType = "text"
	}
	attrs := append([]attribute.KeyValue{}, base...)
	attrs = append(attrs,
		attribute.String("fusion.observation.kind", "content"),
		attribute.String("fusion.content.source", source),
		attribute.String("fusion.content.role", role),
		attribute.String("fusion.content.type", contentType),
		attribute.Int64("fusion.content.size_bytes", size),
		attribute.Bool("fusion.content.truncated", event.ContentTruncated),
	)
	sequence := event.ContentSequence
	if sequence == 0 {
		sequence = event.Seq
	}
	attrs = append(attrs, attribute.Int64("fusion.event.sequence", int64(sequence)))
	if event.MessageID != "" {
		attrs = append(attrs, attribute.String("fusion.content.message_id", event.MessageID))
	}
	if event.ContentSHA256 != "" {
		attrs = append(attrs, attribute.String("fusion.content.sha256", event.ContentSHA256))
	}
	var record otellog.Record
	record.SetTimestamp(event.At)
	record.SetObservedTimestamp(time.Now().UTC())
	record.SetEventName("fusion.observation.content")
	record.SetBody(attribute.StringValue(event.Message))
	record.AddAttributes(attrs...)
	recorder.contentLogger.Emit(ctx, record)
}

func (recorder *otelRecorder) ensureTask(ctx context.Context, snapshot SnapshotView, event EventView) activeSpan {
	if current, ok := recorder.tasks[snapshot.TaskID]; ok {
		return current
	}
	attributes := []attribute.KeyValue{
		attribute.String("fusion.workspace.id", snapshot.WorkspaceID), attribute.String("fusion.task.id", snapshot.TaskID),
		attribute.String("fusion.flow.id", snapshot.FlowID), attribute.String("fusion.flow.version", snapshot.FlowVersion),
		attribute.String("fusion.task.status", snapshot.Status),
	}
	attributes = append(attributes, recorder.correlationAttributes(snapshot)...)
	current := recorder.start(ctx, "task.run", event.At, attributes)
	recorder.tasks[snapshot.TaskID] = current
	return current
}

func (recorder *otelRecorder) start(ctx context.Context, name string, at time.Time, attributes []attribute.KeyValue) activeSpan {
	spanCtx, span := recorder.tracer.Start(ctx, name, trace.WithTimestamp(at), trace.WithAttributes(attributes...))
	return activeSpan{ctx: spanCtx, span: span, start: at}
}

func (recorder *otelRecorder) end(values map[string]activeSpan, key string, event EventView, kind string) {
	current, ok := values[key]
	if !ok {
		return
	}
	if strings.HasSuffix(event.Type, ".failed") {
		current.span.SetStatus(codes.Error, failureCategory(event.Summary))
	} else {
		current.span.SetStatus(codes.Ok, "")
	}
	current.span.End(trace.WithTimestamp(event.At))
	durationMS := event.DurationMS
	if durationMS <= 0 && !current.start.IsZero() {
		durationMS = max(event.At.Sub(current.start).Milliseconds(), 0)
	}
	if durationMS > 0 {
		recorder.durationsMS.Record(current.ctx, durationMS, metric.WithAttributes(attribute.String("fusion.execution.kind", kind)))
	}
	delete(values, key)
}

func (recorder *otelRecorder) parent(values map[string]activeSpan, key string, fallback activeSpan) activeSpan {
	if value, ok := values[key]; ok {
		return value
	}
	return fallback
}

func (recorder *otelRecorder) baseAttributes(snapshot SnapshotView, event EventView) []attribute.KeyValue {
	values := []attribute.KeyValue{
		attribute.String("fusion.workspace.id", snapshot.WorkspaceID), attribute.String("fusion.task.id", snapshot.TaskID),
		attribute.String("fusion.flow.id", snapshot.FlowID), attribute.String("fusion.flow.version", snapshot.FlowVersion),
		attribute.String("fusion.event.type", event.Type), attribute.Int64("fusion.event.sequence", int64(event.Seq)),
	}
	values = append(values, recorder.correlationAttributes(snapshot)...)
	if event.WorkNodeID != "" {
		values = append(values, attribute.String("fusion.worknode.id", event.WorkNodeID), attribute.Int("fusion.stage.attempt", max(event.Attempt, 1)))
		for _, stage := range snapshot.WorkNodes {
			if stage.ID == event.WorkNodeID {
				values = append(values, attribute.String("fusion.stage.title", stage.Title))
				break
			}
		}
	}
	if event.SessionID != "" {
		values = append(values, attribute.String("fusion.session.id", event.SessionID))
	}
	if event.ToolCallID != "" {
		values = append(values, attribute.String("fusion.tool.call_id", event.ToolCallID), attribute.String("gen_ai.tool.name", event.ToolName))
	}
	if event.AgentName != "" {
		values = append(values, attribute.String("gen_ai.agent.name", event.AgentName))
	}
	return values
}

func (recorder *otelRecorder) correlationAttributes(snapshot SnapshotView) []attribute.KeyValue {
	values := make([]attribute.KeyValue, 0, 3)
	workloadKind := snapshot.WorkloadKind
	if workloadKind == "" {
		workloadKind = recorder.workloadKind
	}
	workloadID := snapshot.WorkloadID
	if workloadID == "" {
		workloadID = recorder.workloadID
	}
	if workloadKind != "" {
		values = append(values, attribute.String("fusion.workload.kind", workloadKind))
	}
	if workloadID != "" {
		values = append(values, attribute.String("fusion.workload.id", workloadID))
	}
	runID := snapshot.RunID
	if runID == "" {
		runID = recorder.runID
	}
	if runID != "" {
		values = append(values, attribute.String("fusion.observability.run.id", runID))
	}
	return values
}

func (recorder *otelRecorder) recordTokens(ctx context.Context, base []attribute.KeyValue, event EventView) {
	// The counter is the billable, mutually exclusive token total used by the
	// The persisted llm.tokens series excludes reasoning because reasoning is an informational subset
	// of output for Codex/OpenAI and remains available on the llm.call span.
	for kind, value := range map[string]int64{"input": event.InputTokens, "output": event.OutputTokens, "unclassified": event.UnclassifiedTokens, "cache_read": event.CacheRead, "cache_write": event.CacheWrite} {
		if value > 0 {
			recorder.tokens.Add(ctx, value, metric.WithAttributes(append(metricAttributes(base), attribute.String("gen_ai.token.type", kind))...))
		}
	}
}

func usageAttributes(event EventView) []attribute.KeyValue {
	values := []attribute.KeyValue{
		attribute.String("gen_ai.operation.name", "chat"),
		attribute.Int64("gen_ai.usage.input_tokens", event.InputTokens), attribute.Int64("gen_ai.usage.output_tokens", event.OutputTokens),
		attribute.Int64("fusion.gen_ai.usage.unclassified_tokens", event.UnclassifiedTokens),
		attribute.Int64("fusion.gen_ai.usage.reasoning_tokens", event.ReasoningTokens), attribute.Int64("fusion.gen_ai.usage.cache_read_tokens", event.CacheRead), attribute.Int64("fusion.gen_ai.usage.cache_write_tokens", event.CacheWrite),
	}
	if event.ProviderID != "" {
		values = append(values, attribute.String("gen_ai.provider.name", event.ProviderID))
	}
	if event.ModelID != "" {
		values = append(values, attribute.String("gen_ai.request.model", event.ModelID))
	}
	values = append(values, costSpanAttributes(event.Cost)...)
	return values
}

func costSpanAttributes(cost llmcost.Breakdown) []attribute.KeyValue {
	status := cost.Status
	if status == "" {
		status = llmcost.StatusUnknown
		if cost.Available {
			status = llmcost.StatusComplete
		}
	}
	values := []attribute.KeyValue{
		attribute.String("fusion.gen_ai.cost.status", status),
		attribute.String("fusion.gen_ai.cost.source", cost.Source),
	}
	if cost.Reason != "" {
		values = append(values, attribute.String("fusion.gen_ai.cost.reason", cost.Reason))
	}
	if len(cost.MissingPrices) > 0 {
		values = append(values, attribute.String("fusion.gen_ai.cost.missing_prices", strings.Join(cost.MissingPrices, ",")))
	}
	if !cost.HasAmount() {
		return values
	}
	return append(values,
		attribute.String("fusion.gen_ai.cost.currency", cost.Currency),
		attribute.String("fusion.gen_ai.cost.release_id", cost.ReleaseID),
		attribute.Float64("fusion.gen_ai.cost.input_usd", cost.InputUSD),
		attribute.Float64("fusion.gen_ai.cost.output_usd", cost.OutputUSD),
		attribute.Float64("fusion.gen_ai.cost.reasoning_usd", cost.ReasoningUSD),
		attribute.Float64("fusion.gen_ai.cost.cache_read_usd", cost.CacheReadUSD),
		attribute.Float64("fusion.gen_ai.cost.cache_write_usd", cost.CacheWriteUSD),
		attribute.Float64("fusion.gen_ai.cost.total_usd", cost.TotalUSD),
	)
}

func metricAttributes(values []attribute.KeyValue) []attribute.KeyValue {
	result := make([]attribute.KeyValue, 0, len(values))
	for _, value := range values {
		key := string(value.Key)
		if key == "fusion.workspace.id" || key == "fusion.task.id" || key == "fusion.worknode.id" || key == "fusion.stage.attempt" {
			result = append(result, value)
		}
	}
	return result
}

func spanKey(values ...string) string { return strings.Join(values, "\x00") }

func failureCategory(value string) string {
	value = strings.ToLower(value)
	switch {
	case strings.Contains(value, "timeout"), strings.Contains(value, "deadline"):
		return "timeout"
	case strings.Contains(value, "permission"), strings.Contains(value, "forbidden"), strings.Contains(value, "unauthorized"):
		return "permission_denied"
	case strings.Contains(value, "unavailable"), strings.Contains(value, "connection"):
		return "dependency_unavailable"
	default:
		return "execution_failed"
	}
}

func modelTimingStatus(start, end time.Time) string {
	if start.IsZero() || end.IsZero() {
		return "unknown"
	}
	if start.After(end) {
		return "invalid"
	}
	return "complete"
}
