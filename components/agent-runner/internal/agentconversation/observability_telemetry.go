package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"strconv"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

// executionTelemetry 只记录已提交的原生事件元数据；Store 仍是业务事实的权威来源。
type executionTelemetry struct {
	store              *Store
	recorder           observability.Recorder
	request            native.RunRequest
	pricing            llmcost.Snapshot
	snapshot           observability.SnapshotView
	lastNativeSequence uint64
	lastAt             time.Time
	hasModelCalls      bool
	usageFallbackDone  bool
	turnUsage          *native.Event
	turnUsageAt        time.Time
	activeTools        map[string]struct{}
	closedTools        map[string]struct{}
}

func (s *Server) startExecutionTelemetry(ctx context.Context, request native.RunRequest) *executionTelemetry {
	if s.telemetry == nil {
		return nil
	}
	started, last, err := s.store.nativeTelemetryStart(ctx, request.TurnID)
	if err != nil || started.IsZero() {
		return nil
	}
	turn, err := s.store.telemetryTurn(ctx, request)
	if err != nil {
		return nil
	}
	var model struct{ Pricing llmcost.Snapshot }
	if len(turn.Model) > 0 && json.Unmarshal(turn.Model, &model) != nil {
		return nil
	}
	trace := &executionTelemetry{store: s.store, recorder: s.telemetry, request: request,
		pricing:            model.Pricing,
		lastNativeSequence: last, lastAt: started, activeTools: map[string]struct{}{}, closedTools: map[string]struct{}{}}
	trace.snapshot = observability.SnapshotView{TaskID: request.TurnID, WorkspaceID: request.WorkspaceID,
		Status: "running", RunID: api.ObservabilityRunID(request.WorkspaceID, request.TurnID),
		WorkloadKind: "development_machine", WorkloadID: request.ConversationID,
		ProviderID: request.Model.ProviderID, ModelID: request.Model.ModelID}
	trace.record(ctx, observability.EventView{Type: "session.started", At: started})
	trace.record(ctx, observability.EventView{Type: "session.turn.started", At: started})
	return trace
}

func (s *Store) nativeTelemetryStart(ctx context.Context, turn string) (time.Time, uint64, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT json_extract(document,'$.occurredAt') FROM events
		WHERE turn=? AND (json_extract(document,'$.type')='turn.running'
			OR (json_extract(document,'$.type')='agent.acp'
				AND json_extract(document,'$.data.kind')='session'
				AND json_extract(document,'$.data.status')='running'))
		ORDER BY CASE json_extract(document,'$.type') WHEN 'turn.running' THEN 0 ELSE 1 END,sequence LIMIT 1`, turn).Scan(&raw)
	if err != nil {
		return time.Time{}, 0, err
	}
	started, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, 0, err
	}
	var last uint64
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(CAST(json_extract(document,'$.data.sequence') AS INTEGER)),0)
		FROM events WHERE turn=? AND json_extract(document,'$.type')='agent.acp'`, turn).Scan(&last)
	return started, last, err
}

func (t *executionTelemetry) record(ctx context.Context, event observability.EventView) {
	event.SessionID = t.request.ConversationID
	event.Runtime = t.request.RuntimeID
	t.recorder.Record(ctx, t.snapshot, event)
}

func (t *executionTelemetry) nativeEvent(ctx context.Context, event native.Event) {
	switch event.Kind {
	case "tool", "usage", "completed", "failed":
	default:
		return
	}
	at, err := t.store.nativeTelemetryTime(ctx, t.request.TurnID, event.Sequence)
	if err != nil || at.IsZero() {
		return
	}
	t.nativeEventAt(ctx, event, at)
}

func (t *executionTelemetry) nativeEventAt(ctx context.Context, event native.Event, at time.Time) {
	t.lastNativeSequence, t.lastAt = event.Sequence, at
	switch event.Kind {
	case "tool":
		t.toolEvent(ctx, event, at)
	case "usage":
		t.usageEvent(ctx, event, at)
	case "completed", "failed":
		t.recordFallbackUsage(ctx, &event, at)
	}
}

func (t *executionTelemetry) recordFallbackUsage(ctx context.Context, terminal *native.Event, at time.Time) {
	if t.hasModelCalls || t.usageFallbackDone {
		return
	}
	if t.turnUsage != nil {
		t.usageFallbackDone = t.recordUsage(ctx, *t.turnUsage, t.turnUsageAt)
	} else if terminal != nil && hasUsageValue(*terminal) {
		t.usageFallbackDone = t.recordUsage(ctx, *terminal, at)
	}
}

// observeMemberReconciled 在业务终态提交后补投已持久的成员进度；正文不进入查询或 Span。
func (s *Server) observeMemberReconciled(ctx context.Context, workspace, conversation, turnID string) {
	if s.telemetry == nil {
		return
	}
	s.mu.Lock()
	if _, done := s.memberTraces[turnID]; done {
		s.mu.Unlock()
		return
	}
	s.memberTraces[turnID] = false
	s.mu.Unlock()
	observeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	request := native.RunRequest{WorkspaceID: workspace, ConversationID: conversation, TurnID: turnID}
	turn, err := s.store.telemetryTurn(observeCtx, request)
	if err != nil {
		slog.Warn("read terminal member turn for telemetry", "turn", turnID, "error", err)
		return
	}
	if turn.Status != "succeeded" && turn.Status != "failed" && turn.Status != "canceled" {
		return
	}
	_ = json.Unmarshal(turn.Model, &request.Model)
	trace := s.startExecutionTelemetry(observeCtx, request)
	if trace == nil {
		slog.Warn("member telemetry start unavailable", "turn", turnID)
		return
	}
	if err := s.replayMemberFrames(observeCtx, trace, turnID); err != nil {
		trace.finishIncomplete(observeCtx, turn)
		slog.Warn("member telemetry replay incomplete", "turn", turnID, "error", err)
		return
	}
	trace.finish(observeCtx)
	s.mu.Lock()
	s.memberTraces[turnID] = true
	s.mu.Unlock()
}

func (s *Server) replayMemberFrames(ctx context.Context, trace *executionTelemetry, turnID string) error {
	for after := uint64(0); ; {
		frames, err := s.store.memberTelemetryFrames(ctx, turnID, after)
		if err != nil {
			return err
		}
		for _, frame := range frames {
			trace.nativeEventAt(ctx, frame.event, frame.at)
			after = frame.event.Sequence
		}
		if len(frames) < 128 {
			return nil
		}
	}
}

type memberTelemetryFrame struct {
	event native.Event
	at    time.Time
}

func (s *Store) memberTelemetryFrames(ctx context.Context, turn string, after uint64) (frames []memberTelemetryFrame, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT json_object(
		'sequence',json_extract(document,'$.data.sequence'),'kind',json_extract(document,'$.data.kind'),
		'toolId',json_extract(document,'$.data.toolId'),'status',json_extract(document,'$.data.status'),
		'inputTokens',json_extract(document,'$.data.inputTokens'),'outputTokens',json_extract(document,'$.data.outputTokens'),
		'reasoningTokens',json_extract(document,'$.data.reasoningTokens'),
		'cacheReadTokens',json_extract(document,'$.data.cacheReadTokens'),
		'cacheWriteTokens',json_extract(document,'$.data.cacheWriteTokens'),
		'reasoningIncludedInOutput',json(CASE json_extract(document,'$.data.reasoningIncludedInOutput') WHEN 1 THEN 'true' ELSE 'false' END),
		'usageScope',json_extract(document,'$.data.usageScope'),
		'reportedCostUsd',json_extract(document,'$.data.reportedCostUsd'),
		'contextUsage',json_extract(document,'$.data.contextUsage')),
		json_extract(document,'$.occurredAt') FROM events WHERE turn=?
		AND json_extract(document,'$.type')='agent.acp'
		AND json_extract(document,'$.data.kind') IN ('tool','usage')
		AND CAST(json_extract(document,'$.data.sequence') AS INTEGER)>?
		ORDER BY sequence LIMIT 128`, turn, after)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	frames = make([]memberTelemetryFrame, 0, 128)
	for rows.Next() {
		var raw, timestamp string
		if err = rows.Scan(&raw, &timestamp); err != nil {
			return nil, err
		}
		var frame memberTelemetryFrame
		if err = json.Unmarshal([]byte(raw), &frame.event); err != nil {
			return nil, err
		}
		if frame.at, err = time.Parse(time.RFC3339Nano, timestamp); err != nil {
			return nil, err
		}
		frames = append(frames, frame)
	}
	return frames, rows.Err()
}

func (s *Store) nativeTelemetryTime(ctx context.Context, turn string, sequence uint64) (time.Time, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT json_extract(document,'$.occurredAt') FROM events
		WHERE turn=? AND json_extract(document,'$.type')='agent.acp'
		AND json_extract(document,'$.data.sequence')=?`, turn, sequence).Scan(&raw)
	if err != nil {
		return time.Time{}, err
	}
	return time.Parse(time.RFC3339Nano, raw)
}

func (t *executionTelemetry) toolEvent(ctx context.Context, nativeEvent native.Event, at time.Time) {
	id := nativeEvent.ToolID
	if id == "" {
		return
	}
	if _, closed := t.closedTools[id]; closed {
		return
	}
	name := ""
	if nativeEvent.MCP != nil {
		name = nativeEvent.MCP.Tool
	}
	view := observability.EventView{ToolCallID: id, ToolName: name, At: at, Seq: nativeEvent.Sequence}
	if _, active := t.activeTools[id]; !active {
		view.Type = "session.tool.started"
		t.record(ctx, view)
		t.activeTools[id] = struct{}{}
	}
	switch nativeEvent.Status {
	case "completed":
		view.Type = "session.tool.completed"
	case "failed":
		view.Type = "session.tool.failed"
	default:
		return
	}
	t.record(ctx, view)
	delete(t.activeTools, id)
	t.closedTools[id] = struct{}{}
}

func (t *executionTelemetry) usageEvent(ctx context.Context, event native.Event, at time.Time) {
	switch event.UsageScope {
	case "model_call":
		if t.recordUsage(ctx, event, at) {
			t.hasModelCalls = true
		}
	case "turn":
		if _, err := normalizeTelemetryUsage(event); err == nil && hasUsageValue(event) {
			summary := native.Event{Sequence: event.Sequence, InputTokens: event.InputTokens,
				OutputTokens: event.OutputTokens, ReasoningTokens: event.ReasoningTokens,
				CacheReadTokens: event.CacheReadTokens, CacheWriteTokens: event.CacheWriteTokens,
				ReasoningIncludedInOutput: event.ReasoningIncludedInOutput,
				ReportedCostUSD:           event.ReportedCostUSD, ContextUsage: event.ContextUsage}
			t.turnUsage, t.turnUsageAt = &summary, at
		}
	}
}

func normalizeTelemetryUsage(event native.Event) (llmcost.NormalizedUsage, error) {
	return llmcost.Normalize(llmcost.Usage{
		Input: int64(event.InputTokens), Output: int64(event.OutputTokens), Reasoning: int64(event.ReasoningTokens),
		CacheRead: int64(event.CacheReadTokens), CacheWrite: int64(event.CacheWriteTokens),
		ReasoningIncludedInOutput: event.ReasoningIncludedInOutput,
	})
}

func (t *executionTelemetry) recordUsage(ctx context.Context, event native.Event, at time.Time) bool {
	usage, err := normalizeTelemetryUsage(event)
	if err != nil {
		return false
	}
	view := observability.EventView{Type: "session.usage", Seq: event.Sequence, At: at,
		ModelCallID: t.request.TurnID + "/" + strconv.FormatUint(event.Sequence, 10),
		InputTokens: usage.Input, OutputTokens: usage.OutputTotal,
		ReasoningTokens: usage.Reasoning, CacheRead: usage.CacheRead,
		CacheWrite: usage.CacheWrite, ProviderID: t.request.Model.ProviderID,
		ModelID: t.request.Model.ModelID, Context: telemetryContext(event.ContextUsage),
		Cost: observationCost(usage, event.ReportedCostUSD, t.pricing)}
	t.record(ctx, view)
	return true
}

func telemetryContext(value *native.ContextUsage) *observability.ContextSnapshot {
	if value == nil {
		return nil
	}
	snapshot := &observability.ContextSnapshot{UsedTokens: int64(value.UsedTokens), CapacityTokens: int64(value.CapacityTokens)}
	if value.BreakdownStatus != "available" && value.BreakdownStatus != "" {
		return snapshot
	}
	for _, segment := range value.Breakdown {
		snapshot.Breakdown = append(snapshot.Breakdown, observability.ContextSegment{Category: segment.Category, Tokens: int64(segment.Tokens)})
	}
	return snapshot
}

func reportedCost(value *float64) llmcost.Breakdown {
	if value == nil || *value < 0 || math.IsNaN(*value) || math.IsInf(*value, 0) {
		return llmcost.Breakdown{Status: llmcost.StatusUnknown, Reason: "not_reported"}
	}
	return llmcost.Breakdown{Available: true, Status: llmcost.StatusComplete, Source: "reported", Currency: "USD", TotalUSD: *value}
}

func hasUsageValue(event native.Event) bool {
	return event.InputTokens != 0 || event.OutputTokens != 0 || event.ReasoningTokens != 0 ||
		event.CacheReadTokens != 0 || event.CacheWriteTokens != 0 || event.ReportedCostUSD != nil
}

func (t *executionTelemetry) finish(ctx context.Context) {
	turn, err := t.store.telemetryTurn(ctx, t.request)
	if err != nil {
		return
	}
	t.snapshot.Status = turn.Status
	if turn.Status == "succeeded" {
		t.snapshot.Status = "completed"
	}
	at := t.lastAt
	if turn.Status == "canceled" && turn.StoppedAt != nil {
		at = *turn.StoppedAt
	} else if turn.CompletedAt != nil {
		at = *turn.CompletedAt
	} else if turn.StoppedAt != nil {
		at = *turn.StoppedAt
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	t.recordFallbackUsage(ctx, nil, at)
	terminal, summary := telemetryTerminal(turn)
	t.closeSpans(ctx, at, terminal, summary)
}

func (t *executionTelemetry) finishIncomplete(ctx context.Context, turn api.Turn) {
	t.snapshot.Status = "partial"
	at := t.lastAt
	if turn.CompletedAt != nil {
		at = *turn.CompletedAt
	}
	t.closeSpans(ctx, at, "failed", "telemetry_incomplete")
}

func (t *executionTelemetry) closeSpans(ctx context.Context, at time.Time, terminal, summary string) {
	for id := range t.activeTools {
		t.record(ctx, observability.EventView{Type: "session.tool.failed", ToolCallID: id, At: at, Summary: "interrupted"})
	}
	for _, kind := range []string{"session.turn.", "session.", "task."} {
		t.record(ctx, observability.EventView{Type: kind + terminal, At: at, Summary: summary})
	}
}

func telemetryTerminal(turn api.Turn) (string, string) {
	if turn.Status == "succeeded" {
		return "completed", ""
	}
	if turn.Status == "canceled" {
		return "failed", "canceled"
	}
	if turn.FailureCode == "agent_execution_timeout" {
		return "failed", "timeout"
	}
	return "failed", "execution_failed"
}

func (s *Store) telemetryTurn(ctx context.Context, request native.RunRequest) (api.Turn, error) {
	var raw []byte
	err := s.db.QueryRowContext(ctx, `SELECT t.document FROM turns t JOIN conversations c ON c.id=t.conversation
		WHERE t.id=? AND t.conversation=? AND c.workspace=?`,
		request.TurnID, request.ConversationID, request.WorkspaceID).Scan(&raw)
	if err != nil {
		return api.Turn{}, err
	}
	var turn api.Turn
	if err := json.Unmarshal(raw, &turn); err != nil {
		return api.Turn{}, err
	}
	return turn, nil
}
