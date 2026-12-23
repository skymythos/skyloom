package workspaceagent

import (
	"context"
	"errors"
	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	"time"

	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

// nativeSessionTelemetry records one native session Turn into the
// observability pipeline: the Run row, per-call usage, tool spans, captured
// content and the terminal marker. It is shared by the native session
// hosts so the lifecycle stays identical; a nil receiver records nothing,
// which is how a host without an observability Run uses the same code path.
type nativeSessionTelemetry struct {
	replaying       bool
	startedAt       time.Time
	turnUsageAt     time.Time
	statisticsError error
	worker          *Worker
	lease           Lease
	model           modelconfig.FrozenModel
	sessionID       string
	snapshot        observability.SnapshotView
	capture         *observability.ContentCapture

	activeTools, completedTools map[string]struct{}
	usageEvents                 int
	turnUsage                   *agentbotv1.Event
	terminalRecorded            bool
	deferredStatus              string
}

// newNativeSessionTelemetry ensures the observability Run before any preflight
// check runs, so a Turn rejected during preparation is still attributable.
func (w *Worker) newNativeSessionTelemetry(ctx context.Context, lease Lease, conversation ConversationDetail, model modelconfig.FrozenModel, workloadKind string) (*nativeSessionTelemetry, error) {
	var runID string
	startedAt := lease.Turn.UpdatedAt
	if w.config.ObservabilityRuns != nil {
		run, err := w.config.ObservabilityRuns.Ensure(ctx, observabilityrun.EnsureRequest{
			WorkspaceID: lease.Turn.WorkspaceID, TaskID: lease.Turn.ID, OwnerUserID: lease.Turn.UserID,
			Title: conversation.Conversation.Title, WorkloadKind: workloadKind, WorkloadID: lease.Turn.ConversationID,
			ProviderID: lease.Turn.Model.ProviderID, ModelID: lease.Turn.Model.ModelID, Status: "running",
		})
		if err != nil {
			return nil, err
		}
		runID = run.RunID
		startedAt = run.StartedAt
	}
	snapshot := observability.SnapshotView{TaskID: lease.Turn.ID, WorkspaceID: lease.Turn.WorkspaceID, Status: "running", RunID: runID,
		ProviderID: lease.Turn.Model.ProviderID, ModelID: lease.Turn.Model.ModelID, WorkloadKind: workloadKind, WorkloadID: lease.Turn.ConversationID}
	return &nativeSessionTelemetry{
		worker: w, lease: lease, model: model, sessionID: lease.Turn.ConversationID, snapshot: snapshot, startedAt: startedAt,
		capture:     observability.NewContentCapture(w.config.CaptureObservationContent, w.config.Telemetry, snapshot, model.APIKey),
		activeTools: map[string]struct{}{}, completedTools: map[string]struct{}{}, deferredStatus: "failed",
	}, nil
}

func (t *nativeSessionTelemetry) record(ctx context.Context, event observability.EventView) {
	if t == nil {
		return
	}
	if !t.replaying && t.worker.config.Telemetry != nil {
		t.worker.config.Telemetry.Record(ctx, t.snapshot, event)
	}
	if t.worker.config.ObservabilityRuns != nil && t.worker.config.ObservabilityRuns.Facts != nil {
		if err := t.worker.config.ObservabilityRuns.RecordFacts(ctx, t.snapshot.WorkspaceID, t.snapshot.TaskID, observability.ObservationFacts(t.snapshot, []observability.EventView{event})); err != nil && t.statisticsError == nil {
			t.statisticsError = err
		}
	}
}

// recordStart opens the session and Turn spans on the timeline.
func (t *nativeSessionTelemetry) recordStart(ctx context.Context, conversation ConversationDetail) {
	if t == nil {
		return
	}
	t.record(ctx, observability.EventView{Type: "session.started", SessionID: t.sessionID, Runtime: conversation.Conversation.RuntimeID, At: t.startedAt})
	t.record(ctx, observability.EventView{Type: "session.turn.started", SessionID: t.sessionID, ProviderID: t.lease.Turn.Model.ProviderID, ModelID: t.lease.Turn.Model.ModelID, At: t.startedAt})
}

func (t *nativeSessionTelemetry) recordUsage(ctx context.Context, event agentbotv1.Event, at time.Time) {
	if t == nil {
		return
	}
	t.usageEvents++
	pricingUsage := llmcost.Usage{Input: int64(event.InputTokens), Output: int64(event.OutputTokens), Reasoning: int64(event.ReasoningTokens), CacheRead: int64(event.CacheReadTokens), CacheWrite: int64(event.CacheWriteTokens), ReasoningIncludedInOutput: event.ReasoningIncludedInOutput}
	cost := llmcost.Estimate(pricingUsage, t.model.Pricing)
	input, output := pricingUsage.Input, pricingUsage.Output
	if normalized, err := llmcost.Normalize(pricingUsage); err == nil {
		input, output = normalized.Input, normalized.OutputTotal
	}
	if event.ReportedCostUSD != nil {
		cost = llmcost.Breakdown{Available: true, Status: "complete", Source: "provider_reported", Currency: "USD", TotalUSD: *event.ReportedCostUSD}
	}
	t.record(ctx, observability.EventView{Seq: event.Sequence, UsageScope: event.UsageScope, Type: "session.usage", SessionID: t.sessionID, InputTokens: input, OutputTokens: output, ReasoningTokens: int64(event.ReasoningTokens), CacheRead: int64(event.CacheReadTokens), CacheWrite: int64(event.CacheWriteTokens), ProviderID: t.lease.Turn.Model.ProviderID, ModelID: t.lease.Turn.Model.ModelID, Cost: cost, Context: telemetryContext(event.ContextUsage), At: at})
}

func telemetryContext(usage *agentbotv1.ContextUsage) *observability.ContextSnapshot {
	if usage == nil {
		return nil
	}
	snapshot := &observability.ContextSnapshot{UsedTokens: int64(usage.UsedTokens), CapacityTokens: int64(usage.CapacityTokens)}
	// Trace 尚不携带明细的独立时点；旧快照只在会话界面展示，不能归入本轮 Trace。
	if usage.BreakdownStatus == "stale" {
		return snapshot
	}
	for _, segment := range usage.Breakdown {
		snapshot.Breakdown = append(snapshot.Breakdown, observability.ContextSegment{Category: segment.Category, Tokens: int64(segment.Tokens)})
	}
	return snapshot
}

func (t *nativeSessionTelemetry) closeActiveTools(ctx context.Context, at time.Time, summary string) {
	if t == nil {
		return
	}
	for toolID := range t.activeTools {
		t.record(ctx, observability.EventView{Type: "session.tool.failed", SessionID: t.sessionID, ToolCallID: toolID, ToolName: "native_tool", Summary: summary, At: at})
		delete(t.activeTools, toolID)
	}
}

func (t *nativeSessionTelemetry) markTerminal(ctx context.Context, status string, endedAt time.Time) error {
	if t != nil && t.statisticsError != nil {
		return t.statisticsError
	}
	if t == nil || t.worker.config.ObservabilityRuns == nil {
		return nil
	}
	persistCtx, cancelPersist := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancelPersist()
	run, err := t.worker.config.ObservabilityRuns.MarkTerminal(persistCtx, t.lease.Turn.WorkspaceID, t.lease.Turn.ID, status, endedAt)
	if err != nil || run.EndedAt == nil || t.worker.config.ObservabilityRuns.Facts == nil {
		return err
	}
	fact := observability.TimingFact(run.WorkspaceID, run.TaskID, "terminal", *run.EndedAt, run.EndedAt.Sub(run.StartedAt).Milliseconds(), true, 1, 1)
	fact.UsageKnown, fact.CostKnown = status == "completed", status == "completed"
	return t.worker.config.ObservabilityRuns.RecordFacts(persistCtx, run.WorkspaceID, run.TaskID, []observation.Fact{fact})
}

// recordPreflightFailure closes a Turn that never reached the runtime. It is
// deferred by the caller and does nothing once a terminal state was recorded.
func (t *nativeSessionTelemetry) recordPreflightFailure(ctx context.Context) error {
	if t == nil || t.terminalRecorded || t.worker.config.ObservabilityRuns == nil {
		return nil
	}
	endedAt := time.Now().UTC()
	t.closeActiveTools(ctx, endedAt, "preflight_failed")
	t.snapshot.Status = t.deferredStatus
	t.record(ctx, observability.EventView{Type: "session.turn.failed", SessionID: t.sessionID, Summary: "preflight_failed", At: endedAt})
	t.record(ctx, observability.EventView{Type: "session.failed", SessionID: t.sessionID, Summary: "preflight_failed", At: endedAt})
	t.record(ctx, observability.EventView{Type: "task.failed", Summary: "preflight_failed", At: endedAt})
	return t.markTerminal(ctx, t.deferredStatus, endedAt)
}

// recordRequestContent captures the prompt material of one Turn: the platform
// system context, the bounded history and the new user message.
func (t *nativeSessionTelemetry) recordRequestContent(ctx context.Context, sessionContext string, history []Message, prompt string) {
	if t == nil || !t.worker.config.CaptureObservationContent {
		return
	}
	t.capture.Record(ctx, observability.ContentInput{Role: "system", Source: "platform_system", SessionID: t.sessionID, ContentType: "text", Body: sessionContext})
	for _, item := range history {
		role, source := "prompt", "user_prompt"
		if item.Role == "assistant" {
			role, source = "response", "assistant_history"
		}
		t.capture.Record(ctx, observability.ContentInput{Role: role, Source: source, SessionID: t.sessionID, ContentType: "text", Body: item.Text})
	}
	t.capture.Record(ctx, observability.ContentInput{Role: "prompt", Source: "user_prompt", SessionID: t.sessionID, MessageID: t.lease.Turn.MessageID, ContentType: "text", Body: prompt})
}

// observeEvent projects one persisted ACP event onto the timeline: tool spans
// keep their first started and first terminal frame, usage frames aggregate
// per model call and the turn-scoped frame is held back as a fallback.
func (t *nativeSessionTelemetry) observeEvent(ctx context.Context, event agentbotv1.Event, at time.Time) {
	if t == nil {
		return
	}
	if !t.replaying {
		t.worker.captureNativeEvent(ctx, t.capture, t.sessionID, event)
	}
	t.observeToolEvent(ctx, event, at)
	if event.Kind == "usage" {
		if event.UsageScope == "model_call" {
			t.recordUsage(ctx, event, at)
			return
		}
		if event.UsageScope == "turn" {
			held := event
			t.turnUsage = &held
			t.turnUsageAt = at
		}
		if event.ContextUsage != nil {
			t.record(ctx, observability.EventView{Seq: event.Sequence, Type: "session.context.updated", SessionID: t.sessionID, Context: telemetryContext(event.ContextUsage), At: at})
		}
	}
}

// recordFailure closes the Turn as failed or canceled and returns the error of
// persisting the terminal Run, which the caller joins with the Turn failure.
func (t *nativeSessionTelemetry) recordFailure(ctx context.Context, code string, cause error) error {
	if t == nil {
		return nil
	}
	endedAt := time.Now().UTC()
	if t.turnUsage != nil {
		t.recordUsage(ctx, *t.turnUsage, t.turnUsageAt)
	}
	t.closeActiveTools(ctx, endedAt, code)
	status := "failed"
	if errors.Is(cause, context.Canceled) {
		status = "canceled"
	}
	t.snapshot.Status = status
	t.record(ctx, observability.EventView{Type: "session.turn.failed", SessionID: t.sessionID, Summary: code, At: endedAt})
	t.record(ctx, observability.EventView{Type: "session.failed", SessionID: t.sessionID, Summary: code, At: endedAt})
	t.record(ctx, observability.EventView{Type: "task.failed", Summary: code, At: endedAt})
	err := t.markTerminal(ctx, status, endedAt)
	t.terminalRecorded = true
	return err
}

// recordCompletion closes a Turn whose assistant message is already persisted.
// A runtime that reported no usage frame falls back to the terminal totals so
// the Run still carries token counts, marked as an unpriced estimate.
func (t *nativeSessionTelemetry) recordCompletion(ctx context.Context, final agentbotv1.Event) error {
	if t == nil {
		return nil
	}
	t.deferredStatus = "completed"
	endedAt := time.Now().UTC()
	if t.usageEvents == 0 && t.turnUsage != nil {
		t.recordUsage(ctx, *t.turnUsage, t.turnUsageAt)
	}
	if t.usageEvents == 0 && (final.InputTokens > 0 || final.OutputTokens > 0) {
		t.recordUsage(ctx, agentbotv1.Event{Sequence: final.Sequence, InputTokens: final.InputTokens, OutputTokens: final.OutputTokens}, endedAt)
	}
	t.record(ctx, observability.EventView{Type: "session.turn.completed", SessionID: t.sessionID, At: endedAt})
	t.record(ctx, observability.EventView{Type: "session.completed", SessionID: t.sessionID, At: endedAt})
	t.snapshot.Status = "completed"
	t.record(ctx, observability.EventView{Type: "task.completed", At: endedAt})
	if err := t.markTerminal(ctx, "completed", endedAt); err != nil {
		return err
	}
	t.terminalRecorded = true
	return nil
}

func (t *nativeSessionTelemetry) observeToolEvent(ctx context.Context, event agentbotv1.Event, at time.Time) {
	if event.Kind != "tool" || event.ToolID == "" {
		return
	}
	if event.Status == "completed" || event.Status == "failed" {
		if _, completed := t.completedTools[event.ToolID]; completed {
			return
		}
		t.record(ctx, observability.EventView{Seq: event.Sequence, Type: "session.tool." + event.Status, SessionID: t.sessionID, ToolCallID: event.ToolID, ToolName: "native_tool", Summary: event.ErrorCode, At: at})
		delete(t.activeTools, event.ToolID)
		t.completedTools[event.ToolID] = struct{}{}
	} else if _, active := t.activeTools[event.ToolID]; !active {
		t.record(ctx, observability.EventView{Seq: event.Sequence, Type: "session.tool.started", SessionID: t.sessionID, ToolCallID: event.ToolID, ToolName: "native_tool", At: at})
		t.activeTools[event.ToolID] = struct{}{}
	}
}
