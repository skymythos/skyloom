package observability

import (
	"fmt"
	"math"
	"time"

	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
)

// ObservationFacts 只转换持久事件中的直接调用，父级汇总不产生新的计费项。
func ObservationFacts(snapshot SnapshotView, events []EventView) []observation.Fact {
	facts := make([]observation.Fact, 0, len(events))
	for _, event := range events {
		f := observation.Fact{WorkspaceID: snapshot.WorkspaceID, ExecutionID: snapshot.TaskID, At: event.At, NodeID: event.WorkNodeID, AgentID: event.SessionID, AttemptID: fmt.Sprint(event.Attempt), Sequence: event.Seq, ModelID: event.ModelID, ProviderID: event.ProviderID}
		if f.ModelID == "" {
			f.ModelID = snapshot.ModelID
		}
		if f.ProviderID == "" {
			f.ProviderID = snapshot.ProviderID
		}
		switch event.Type {
		case "session.usage":
			f = usageFact(f, event, snapshot.TaskID)
		case "session.turn.started":
			f.Kind = "turn"
			f.Quantity = 1
			f.ID = stableID("turn", snapshot.TaskID, event.WorkNodeID, event.SessionID, fmt.Sprint(event.Attempt), fmt.Sprint(event.Seq), 32)
		case "session.tool.started":
			f.Kind = "tool"
			f.Quantity = 1
			f.ID = stableID("tool", snapshot.TaskID, event.WorkNodeID, event.SessionID, event.ToolCallID, fmt.Sprint(event.Attempt), 32)
		default:
			continue
		}
		facts = append(facts, f)
	}
	return facts
}

// TimingFact 的版本取自源事件；恢复后的累计值覆盖旧时点，重复查询不会重新计时。
func TimingFact(workspace, execution, version string, at time.Time, millis int64, complete bool, generation, sequence uint64) observation.Fact {
	return observation.Fact{ID: "timing/" + version, WorkspaceID: workspace, ExecutionID: execution, Kind: "timing", At: at, ActiveMillis: millis, Complete: complete, UsageKnown: complete, CostKnown: complete, Generation: generation, Sequence: sequence}
}

func usageFact(f observation.Fact, event EventView, execution string) observation.Fact {
	f.Kind = "usage"
	if event.UsageScope == "turn" {
		f.Kind = "fallback_usage"
	}
	f.UsageKnown = true
	f.ID = stableID("usage", execution, event.WorkNodeID, event.SessionID, fmt.Sprint(event.Attempt), fmt.Sprint(event.Seq), event.ModelCallID, 32)
	f.InputTokens, f.OutputTokens, f.ReasoningTokens = event.InputTokens, event.OutputTokens, event.ReasoningTokens
	f.UnclassifiedTokens = event.UnclassifiedTokens
	f.CacheReadTokens, f.CacheWriteTokens = event.CacheRead, event.CacheWrite
	f.CostKnown, f.CostSource, f.PriceReleaseID = event.Cost.Available, event.Cost.Source, event.Cost.ReleaseID
	if f.UnclassifiedTokens > 0 && f.CostSource != "provider_reported" {
		f.CostKnown = false
	}
	if event.Cost.HasAmount() {
		f.CostMicros = int64(math.Round(event.Cost.TotalUSD * 1e6))
	}
	return f
}
