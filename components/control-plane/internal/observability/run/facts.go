package observabilityrun

import (
	"context"
	"errors"

	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

// WriteFacts 在确认源端记录或回收 Sandbox 之前同步写入唯一统计存储。
func (s *Service) WriteFacts(ctx context.Context, workspace, execution string, facts []observation.Fact) error {
	if s.Facts == nil {
		return errors.New("GreptimeDB execution statistics is not configured")
	}
	if _, ok := s.repository.(factJournal); ok {
		if run, err := s.repository.GetByTask(ctx, execution); err == nil && run.WorkspaceID == workspace {
			if err := s.flushFactRun(ctx, run.RunID); err != nil {
				return err
			}
		} else if err != nil && !errors.Is(err, ErrRunNotFound) {
			return err
		}
	}
	return s.Facts.Write(ctx, workspace, execution, facts)
}

func (s *Service) hydrateFacts(ctx context.Context, workspace string, runs []Run) error {
	if s.Facts == nil {
		return nil
	}
	for start := 0; start < len(runs); start += 200 {
		batch := runs[start:min(start+200, len(runs))]
		ids := make([]string, len(batch))
		for i, run := range batch {
			ids[i] = run.TaskID
		}
		values, err := s.Facts.Read(ctx, workspace, ids)
		if err != nil {
			return err
		}
		for i := range batch {
			applyFacts(&batch[i], values[batch[i].TaskID])
		}
	}
	return nil
}

func applyFacts(run *Run, value observability.FactSummary) {
	if run.WorkloadKind == WorkloadKindManagedAgent && !value.UsageKnown && run.UsageKnown {
		return
	}
	run.InputTokens, run.OutputTokens = value.InputTokens, value.OutputTokens
	run.ReasoningTokens, run.CacheReadTokens, run.CacheWriteTokens = value.ReasoningTokens, value.CacheReadTokens, value.CacheWriteTokens
	run.UnclassifiedTokens = value.UnclassifiedTokens
	run.EstimatedCostUSD = float64(value.CostMicros) / 1e6
	run.CostKnown, run.UsageKnown = value.CostKnown, value.UsageKnown
	if run.ExecutionGeneration > value.Generation {
		run.CostKnown, run.UsageKnown = false, false
	}
	run.DurationMillis, run.ToolCalls = value.ActiveMillis, int(value.ToolCalls)
	run.Turns = int(value.Turns)
}
