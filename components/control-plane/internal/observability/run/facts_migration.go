package observabilityrun

import (
	"context"
	"encoding/json"
	"math"

	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

// MigrateFacts 在开始写 metadata-only 索引前迁移已保存的统计；失败中止启动，重跑幂等。
// 旧记录没有逐调用明细时保留原有汇总证据，不补造调用身份。
func (r *PostgresRepository) MigrateFacts(ctx context.Context, store observability.FactStore) error {
	after := ""
	for {
		batch, err := r.legacyFactBatch(ctx, after)
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			return nil
		}
		for _, raw := range batch {
			id, err := r.migrateFactRow(ctx, store, raw)
			if err != nil {
				return err
			}
			after = id
		}
	}
}

func (r *PostgresRepository) legacyFactBatch(ctx context.Context, after string) ([][]byte, error) {
	rows, err := r.pool.Query(ctx, `SELECT payload FROM observability_runs WHERE run_id>$1 AND (payload ? 'inputTokens' OR payload ? 'durationMillis') ORDER BY run_id LIMIT 100`, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result [][]byte
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		result = append(result, raw)
	}
	return result, rows.Err()
}

func legacyFacts(run Run) []observation.Fact {
	var facts []observation.Fact
	if run.UsageKnown || run.UnclassifiedTokens > 0 || run.InputTokens+run.OutputTokens+run.CacheReadTokens+run.CacheWriteTokens > 0 || run.CostKnown || run.EstimatedCostUSD > 0 {
		facts = append(facts, observation.Fact{ID: "legacy/total", Kind: "legacy_usage", WorkspaceID: run.WorkspaceID, ExecutionID: run.TaskID, At: run.StartedAt, InputTokens: run.InputTokens, OutputTokens: run.OutputTokens, UnclassifiedTokens: run.UnclassifiedTokens, ReasoningTokens: run.ReasoningTokens, CacheReadTokens: run.CacheReadTokens, CacheWriteTokens: run.CacheWriteTokens, CostMicros: int64(math.Round(run.EstimatedCostUSD * 1e6)), CostKnown: run.CostKnown, UsageKnown: run.UsageKnown, CostSource: "legacy_run_index", Complete: run.UsageKnown})
	}
	for kind, quantity := range map[string]int{"legacy_tool": run.ToolCalls, "legacy_turn": run.Turns} {
		if quantity > 0 {
			facts = append(facts, observation.Fact{ID: "legacy/" + kind, Kind: kind, Quantity: int64(quantity), WorkspaceID: run.WorkspaceID, ExecutionID: run.TaskID, At: run.StartedAt})
		}
	}
	if run.EndedAt != nil {
		fact := observability.TimingFact(run.WorkspaceID, run.TaskID, "legacy", *run.EndedAt, run.DurationMillis, true, 0, 0)
		if run.DurationMillis == 0 {
			fact.Kind = "seal"
		}
		fact.UsageKnown, fact.CostKnown = run.Status == "completed", run.Status == "completed"
		facts = append(facts, fact)
	}
	return facts
}

func (r *PostgresRepository) migrateFactRow(ctx context.Context, store observability.FactStore, raw []byte) (string, error) {
	var run Run
	if err := json.Unmarshal(raw, &run); err != nil {
		return "", err
	}
	if err := store.Write(ctx, run.WorkspaceID, run.TaskID, legacyFacts(run)); err != nil {
		return "", err
	}
	if _, err := r.pool.Exec(ctx, `UPDATE observability_runs SET payload=payload-$2::text[] WHERE run_id=$1 AND payload=$3::jsonb`, run.RunID, statisticFields, string(raw)); err != nil {
		return "", err
	}
	return run.RunID, nil
}
