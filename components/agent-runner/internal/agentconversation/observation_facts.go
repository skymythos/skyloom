package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

func fillObservationFacts(ctx context.Context, tx *sql.Tx, value *api.ObservabilitySnapshot, turn api.Turn, pricing llmcost.Snapshot) error {
	samples, err := readTurnUsageSamples(ctx, tx, turn.ID, analyticsWindow{})
	if err != nil {
		return err
	}
	calls := observationUsageSamples(samples)
	views := make([]observability.EventView, 0, len(calls))
	for _, call := range calls {
		if call.UsageScope == "" && !hasUsageValue(call) {
			continue
		}
		usage, err := normalizeTelemetryUsage(call)
		if err != nil {
			return err
		}
		if len(samples.calls) == 0 {
			call.UsageScope = "turn"
		}
		at := samples.times[call.Sequence]
		cost := observationCost(usage, call.ReportedCostUSD, pricing)
		views = append(views, observability.EventView{Seq: call.Sequence, UsageScope: call.UsageScope, Type: "session.usage", SessionID: value.ConversationID, At: at, InputTokens: usage.Input, OutputTokens: usage.OutputTotal, ReasoningTokens: int64(call.ReasoningTokens), CacheRead: int64(call.CacheReadTokens), CacheWrite: int64(call.CacheWriteTokens), Cost: cost, ModelID: value.ModelID, ProviderID: value.ProviderID})
	}
	value.Facts = observability.ObservationFacts(observability.SnapshotView{WorkspaceID: value.WorkspaceID, TaskID: turn.ID}, views)
	appendObservationCost(value, samples)
	if value.EndedAt != nil && !value.StartedAt.IsZero() {
		fact := observability.TimingFact(value.WorkspaceID, turn.ID, fmt.Sprintf("%s/%d", value.SourceEpoch, value.Revision), *value.EndedAt, value.EndedAt.Sub(value.StartedAt).Milliseconds(), true, 1, value.Revision)
		fact.UsageKnown, fact.CostKnown = value.Status == "succeeded", value.Status == "succeeded"
		value.Facts = append(value.Facts, fact)
	}
	if !value.StartedAt.IsZero() {
		value.Facts = append(value.Facts, observability.ObservationFacts(observability.SnapshotView{WorkspaceID: value.WorkspaceID, TaskID: value.TurnID, ModelID: value.ModelID, ProviderID: value.ProviderID}, []observability.EventView{{Type: "session.turn.started", SessionID: value.ConversationID, At: value.StartedAt}})...)
	}
	return fillObservationTools(ctx, tx, value)
}

func observationCost(usage llmcost.NormalizedUsage, reported *float64, pricing llmcost.Snapshot) llmcost.Breakdown {
	if cost := reportedCost(reported); cost.Available {
		return cost
	}
	return llmcost.Estimate(llmcost.Usage{Input: usage.Input, Output: usage.OutputTotal, Reasoning: usage.Reasoning, CacheRead: usage.CacheRead, CacheWrite: usage.CacheWrite, ReasoningIncludedInOutput: true}, pricing)
}

func fillObservationTools(ctx context.Context, tx *sql.Tx, value *api.ObservabilitySnapshot) error {
	rows, err := tx.QueryContext(ctx, `SELECT document FROM events WHERE turn=? AND json_extract(document,'$.type')='agent.acp' AND json_extract(document,'$.data.kind')='tool' ORDER BY sequence`, value.TurnID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	seen := map[string]bool{}
	var views []observability.EventView
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		var envelope api.Event
		if err := json.Unmarshal(raw, &envelope); err != nil {
			return err
		}
		var event native.Event
		if err := json.Unmarshal(envelope.Data, &event); err != nil {
			return err
		}
		if event.ToolID == "" || seen[event.ToolID] {
			continue
		}
		seen[event.ToolID] = true
		views = append(views, observability.EventView{Seq: event.Sequence, Type: "session.tool.started", ToolCallID: event.ToolID, SessionID: value.ConversationID, At: envelope.OccurredAt})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	value.Facts = append(value.Facts, observability.ObservationFacts(observability.SnapshotView{WorkspaceID: value.WorkspaceID, TaskID: value.TurnID}, views)...)
	return nil
}

func observationUsageSamples(samples usageSamples) []native.Event {
	calls := samples.calls
	if len(calls) == 0 && samples.total != nil {
		calls = []native.Event{*samples.total}
	}
	if len(calls) == 0 && samples.completed != nil && hasUsageValue(*samples.completed) {
		calls = []native.Event{*samples.completed}
	}
	return calls
}

func appendObservationCost(value *api.ObservabilitySnapshot, samples usageSamples) {
	if samples.total != nil && samples.total.ReportedCostUSD != nil {
		cost := reportedCost(samples.total.ReportedCostUSD)
		if cost.Available && len(value.Facts) > 0 {
			f := value.Facts[len(value.Facts)-1]
			f.ID = "cost/turn-total"
			f.At = samples.times[samples.total.Sequence]
			f.Kind = "cost_total"
			f.Sequence = samples.total.Sequence
			f.InputTokens, f.OutputTokens, f.UnclassifiedTokens, f.ReasoningTokens, f.CacheReadTokens, f.CacheWriteTokens = 0, 0, 0, 0, 0, 0
			f.CostMicros = int64(math.Round(cost.TotalUSD * 1e6))
			f.CostKnown = true
			f.CostSource = "provider_reported"
			value.Facts = append(value.Facts, f)
		}
	}

}
