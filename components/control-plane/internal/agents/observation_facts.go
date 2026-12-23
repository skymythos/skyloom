package agentsservice

import (
	"context"
	"fmt"
	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	"time"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

type flowFactStore interface {
	EnsureFlowFacts(context.Context) error
	WriteFlowExecution(context.Context, string, string, string, time.Time) error
	ReadFlowCosts(context.Context, string) (map[string]observability.FlowCosts, error)
}

func (s *Service) writeObservationFacts(ctx context.Context, run automation.Run) error {
	if s.Facts == nil {
		return nil
	}
	return writeRunFacts(ctx, s.Facts, run)
}

func writeRunFacts(ctx context.Context, store observability.FactStore, run automation.Run) error {
	if err := writeFlowExecution(ctx, store, run); err != nil {
		return err
	}
	return store.Write(ctx, run.WorkspaceID, run.ID, automationFacts(run))
}

func writeFlowExecution(ctx context.Context, store observability.FactStore, run automation.Run) error {
	if flows, ok := store.(flowFactStore); ok && !run.Trial {
		return flows.WriteFlowExecution(ctx, run.WorkspaceID, run.ID, run.DefinitionID, run.CreatedAt)
	}
	return nil
}

func (s *Service) hydrateFlowCosts(ctx context.Context, workspace string, rows []FlowOverview) error {
	if len(rows) == 0 {
		return nil
	}
	store, ok := s.Facts.(flowFactStore)
	if !ok {
		return nil
	}
	values, err := store.ReadFlowCosts(ctx, workspace)
	if err != nil {
		return err
	}
	for i := range rows {
		value := values[rows[i].ID]
		rows[i].Statistics.CostMicros = value.CostMicros
		rows[i].Statistics.CostKnown = value.UnknownRuns == 0 && value.Runs == rows[i].Statistics.TotalRuns
	}
	return nil
}

func automationFacts(run automation.Run) []observation.Fact {
	facts := append([]observation.Fact(nil), run.Observations...)
	hasTiming := false
	for _, fact := range facts {
		hasTiming = hasTiming || fact.Kind == "timing" || fact.Kind == "seal"
	}
	facts = append(facts, automation.LegacyObservationFacts(run, facts)...)
	if !hasTiming && !run.UpdatedAt.IsZero() {
		fact := observability.TimingFact(run.WorkspaceID, run.ID, fmt.Sprint(run.Sequence), run.UpdatedAt, run.ActiveMillis, terminalRunStatus(run.Status), runGeneration(run), run.Sequence)
		fact.UsageKnown, fact.CostKnown = run.Status == "succeeded", run.Status == "succeeded"
		if run.ActiveMillis == 0 {
			fact.Kind = "seal"
		}
		facts = append(facts, fact)
	}
	return facts
}

func automationUsage(value observability.FactSummary) *automation.Usage {
	if value.Calls == 0 {
		return nil
	}
	return &automation.Usage{InputTokens: value.InputTokens + value.CacheReadTokens + value.CacheWriteTokens, OutputTokens: value.OutputTokens, CostMicros: value.CostMicros, CostKnown: value.CostKnown}
}

func (s *Service) writeToolFacts(ctx context.Context, run automation.Run, calls []automation.ToolCall) error {
	if s.Facts == nil {
		return nil
	}
	var facts []observation.Fact
	for _, call := range calls {
		if call.StartedAt == nil {
			continue
		}
		facts = append(facts, observation.Fact{ID: "tool/" + call.ID, Kind: "tool", Quantity: 1, WorkspaceID: run.WorkspaceID, ExecutionID: run.ID, NodeID: call.NodeID, AgentID: call.SessionID, AttemptID: call.AttemptID, At: *call.StartedAt})
	}
	return s.Facts.Write(ctx, run.WorkspaceID, run.ID, facts)
}

func (s *Service) hydrateRunFacts(ctx context.Context, workspace string, page *RunPage) error {
	if s.Facts == nil {
		return nil
	}
	ids := make([]string, len(page.Runs))
	for i, run := range page.Runs {
		ids[i] = run.ID
	}
	values, err := s.Facts.Read(ctx, workspace, ids)
	if err != nil {
		return err
	}
	for i := range page.Runs {
		applyRunFacts(&page.Runs[i].Run, values[page.Runs[i].ID])
	}
	return nil
}

func applyRunFacts(run *automation.Run, summary observability.FactSummary) {
	if summary.ActiveMillis > 0 {
		run.ActiveMillis = summary.ActiveMillis
	} else if run.ActiveMillis == 0 {
		if fallback := fallbackRunActiveMillis(*run); fallback > 0 {
			run.ActiveMillis = fallback
		}
	}
	if usage := automationUsage(summary); usage != nil {
		run.Usage = usage
	}
}

func fallbackRunActiveMillis(run automation.Run) int64 {
	var total int64
	for _, node := range run.Nodes {
		if !node.StartedAt.IsZero() && !node.FinishedAt.IsZero() && node.FinishedAt.After(node.StartedAt) {
			total += node.FinishedAt.Sub(node.StartedAt).Milliseconds()
		}
	}
	return total
}
