package workspaceagent

import (
	"context"
	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

func (w *Worker) runtimeObserver(lease Lease, conversation ConversationDetail, model modelconfig.FrozenModel, abort context.CancelFunc) (agentruntime.RuntimeObserver, func() error) {
	if w.config.Telemetry == nil && (w.config.ObservabilityRuns == nil || w.config.ObservabilityRuns.Facts == nil) {
		return nil, func() error { return nil }
	}
	snapshot := observability.SnapshotView{TaskID: lease.Turn.ID, WorkspaceID: lease.Turn.WorkspaceID, Status: "running", ProviderID: lease.Turn.Model.ProviderID, ModelID: lease.Turn.Model.ModelID, WorkloadKind: "assistant", WorkloadID: lease.Turn.ConversationID}
	capture := observability.NewContentCapture(w.config.CaptureObservationContent, w.config.Telemetry, snapshot, model.APIKey)
	record, statisticsError := w.runtimeEventRecorder(snapshot, abort)
	observer := agentruntime.RuntimeObserverFunc(func(ctx context.Context, call agentruntime.RuntimeCallObservation) {
		at := call.EndedAt
		if at.IsZero() {
			at = call.StartedAt
		}
		if at.IsZero() {
			at = time.Now().UTC()
		}
		switch call.Kind {
		case agentruntime.RuntimeCallModel:
			if call.Phase == agentruntime.RuntimeCallStarted {
				return
			}
			usage := call.Usage
			pricingUsage := llmcost.Usage{Input: int64(usage.InputTokens), Output: int64(usage.OutputTokens), Reasoning: int64(usage.ReasoningTokens), CacheRead: int64(usage.CacheReadTokens), CacheWrite: int64(usage.CacheWriteTokens), InputIncludesCache: true, ReasoningIncludedInOutput: call.ReasoningIncludedInOutput}
			cost := llmcost.Estimate(pricingUsage, model.Pricing)
			input, output := pricingUsage.Input, pricingUsage.Output
			if normalized, err := llmcost.Normalize(pricingUsage); err == nil {
				input, output = normalized.Input, normalized.OutputTotal
			}
			record(ctx, observability.EventView{Type: "session.usage", SessionID: conversation.Conversation.ID, ModelCallID: call.CallID, ModelCallStartedAt: call.StartedAt, InputTokens: input, OutputTokens: output, UnclassifiedTokens: max(int64(usage.TotalTokens)-int64(usage.InputTokens)-int64(usage.OutputTokens), 0), ReasoningTokens: int64(usage.ReasoningTokens), CacheRead: int64(usage.CacheReadTokens), CacheWrite: int64(usage.CacheWriteTokens), ProviderID: lease.Turn.Model.ProviderID, ModelID: lease.Turn.Model.ModelID, Cost: cost, Summary: string(call.Phase), At: at})
			captureObservedContent(ctx, capture, conversation.Conversation.ID, call.Content, false, at)
		case agentruntime.RuntimeCallTool:
			record(ctx, observability.EventView{Type: "session.tool." + string(call.Phase), SessionID: conversation.Conversation.ID, ToolCallID: call.CallID, ToolName: call.ToolName, At: at})
			captureObservedContent(ctx, capture, conversation.Conversation.ID, call.Content, true, at)
		}
	})
	return observer, statisticsError
}

func (w *Worker) ensureRuntimeRun(ctx context.Context, lease Lease, conversation ConversationDetail) (observabilityrun.Run, error) {
	if w.config.ObservabilityRuns == nil {
		return observabilityrun.Run{}, nil
	}
	run, err := w.config.ObservabilityRuns.Ensure(ctx, observabilityrun.EnsureRequest{WorkspaceID: lease.Turn.WorkspaceID, TaskID: lease.Turn.ID, OwnerUserID: lease.Turn.UserID, Title: conversation.Conversation.Title, WorkloadKind: "assistant", WorkloadID: lease.Turn.ConversationID, ProviderID: lease.Turn.Model.ProviderID, ModelID: lease.Turn.Model.ModelID, Status: "running"})
	if err != nil {
		return run, err
	}
	facts := observability.ObservationFacts(observability.SnapshotView{WorkspaceID: run.WorkspaceID, TaskID: run.TaskID, ModelID: run.ModelID, ProviderID: run.ProviderID}, []observability.EventView{{Type: "session.turn.started", SessionID: conversation.Conversation.ID, At: run.StartedAt}})
	return run, w.config.ObservabilityRuns.RecordFacts(ctx, run.WorkspaceID, run.TaskID, facts)
}

func (w *Worker) persistRuntimeRun(ctx context.Context, run observabilityrun.Run, status string) error {
	if w.config.ObservabilityRuns == nil || run.RunID == "" {
		return nil
	}
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	stored, err := w.config.ObservabilityRuns.MarkTerminal(persistCtx, run.WorkspaceID, run.TaskID, status, time.Now().UTC())
	if err != nil || stored.EndedAt == nil || w.config.ObservabilityRuns.Facts == nil {
		return err
	}
	fact := observability.TimingFact(run.WorkspaceID, run.TaskID, "terminal", *stored.EndedAt, stored.EndedAt.Sub(stored.StartedAt).Milliseconds(), true, 1, 1)
	fact.UsageKnown, fact.CostKnown = status == "completed", status == "completed"
	return w.config.ObservabilityRuns.RecordFacts(persistCtx, run.WorkspaceID, run.TaskID, []observation.Fact{fact})
}

func (w *Worker) captureRuntimeRequest(ctx context.Context, lease Lease, conversation ConversationDetail, model modelconfig.FrozenModel, request agentruntime.RuntimeRequest) {
	if !w.config.CaptureObservationContent || w.config.Telemetry == nil {
		return
	}
	snapshot := observability.SnapshotView{TaskID: lease.Turn.ID, WorkspaceID: lease.Turn.WorkspaceID, Status: "running", ProviderID: lease.Turn.Model.ProviderID, ModelID: lease.Turn.Model.ModelID, WorkloadKind: "assistant", WorkloadID: lease.Turn.ConversationID}
	capture := observability.NewContentCapture(true, w.config.Telemetry, snapshot, model.APIKey)
	for _, body := range []string{request.SystemPrompt, request.PersonalContext, request.TrustedContext} {
		capture.Record(ctx, observability.ContentInput{Role: "system", Source: "platform_system", SessionID: conversation.Conversation.ID, ContentType: "text", Body: body})
	}
	for _, item := range request.History {
		role, source := "prompt", "user_prompt"
		if item.Role == "assistant" {
			role, source = "response", "assistant_history"
		}
		capture.Record(ctx, observability.ContentInput{Role: role, Source: source, SessionID: conversation.Conversation.ID, ContentType: "text", Body: item.Text})
	}
	capture.Record(ctx, observability.ContentInput{Role: "prompt", Source: "user_prompt", SessionID: conversation.Conversation.ID, MessageID: lease.Turn.MessageID, ContentType: "text", Body: request.UserMessage})
}

func (w *Worker) runtimeEventRecorder(snapshot observability.SnapshotView, abort context.CancelFunc) (func(context.Context, observability.EventView), func() error) {
	var mu sync.Mutex
	var failure error
	record := func(ctx context.Context, event observability.EventView) {
		if w.config.Telemetry != nil {
			w.config.Telemetry.Record(ctx, snapshot, event)
		}
		if w.config.ObservabilityRuns == nil {
			return
		}
		err := w.config.ObservabilityRuns.RecordFacts(ctx, snapshot.WorkspaceID, snapshot.TaskID, observability.ObservationFacts(snapshot, []observability.EventView{event}))
		if err == nil {
			return
		}
		mu.Lock()
		if failure == nil {
			failure = err
		}
		mu.Unlock()
		if abort != nil {
			abort()
		}

	}
	return record, func() error { mu.Lock(); defer mu.Unlock(); return failure }
}

func captureObservedContent(ctx context.Context, capture *observability.ContentCapture, session string, content *agentruntime.RuntimeCallContent, includeInput bool, at time.Time) {
	if content == nil {
		return
	}
	items := append([]agentruntime.RuntimeContentItem(nil), content.Output...)
	if includeInput {
		items = append(items, content.Input...)
	}
	for _, item := range items {
		capture.Record(ctx, observability.ContentInput{Role: item.Role, Source: item.Source, SessionID: session, MessageID: item.MessageID, ContentType: item.ContentType, Body: item.Body, At: at})
	}
}
