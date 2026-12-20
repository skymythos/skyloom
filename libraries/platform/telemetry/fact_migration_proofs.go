package observability

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
)

type migrationFactKey struct {
	owner FactMigrationID
	event string
	at    int64
}

func canonicalMigrationFacts(sources []FactMigration, current map[FactMigrationID]bool) []observation.Fact {
	values := []observation.Fact{}
	positions := map[migrationFactKey]int{}
	for _, source := range sources {
		if !current[source.ID] {
			continue
		}
		for _, fact := range source.Facts {
			key := migrationFactKey{source.ID, fact.ID, fact.At.UnixNano()}
			if position, exists := positions[key]; exists {
				values[position] = fact
			} else {
				positions[key] = len(values)
				values = append(values, fact)
			}
		}
	}
	return values
}

func (s *GreptimeFacts) verifyMigrationFacts(ctx context.Context, sources []FactMigration, current map[FactMigrationID]bool) error {
	facts := canonicalMigrationFacts(sources, current)
	for start := 0; start < len(facts); start += 500 {
		batch := facts[start:min(start+500, len(facts))]
		rows, err := s.sql(ctx, migrationFactProofSQL(batch))
		if err != nil {
			return err
		}
		matched := map[int]bool{}
		for _, row := range rows {
			index, err := strconv.Atoi(row["candidate"])
			if err != nil || index < 0 || index >= len(batch) {
				return errors.New("invalid fact migration proof response")
			}
			matched[index] = true
		}
		for index, fact := range batch {
			if !matched[index] {
				current[FactMigrationID{fact.WorkspaceID, fact.ExecutionID}] = false
			}
		}
	}
	return nil
}

// 完整列比较验证目标真实值；响应只返回匹配序号，避免把事实明细搬回控制面。
// occurred_at用纳秒整数比较，保留源事实的时间身份而不依赖HTTP时间显示格式。
func migrationFactProofSQL(facts []observation.Fact) string {
	values := make([]string, 0, len(facts))
	for index, fact := range facts {
		values = append(values, "("+strconv.Itoa(index)+","+strconv.FormatInt(fact.At.UnixNano(), 10)+","+strings.TrimPrefix(factValues(fact), "("))
	}
	conditions := []string{"CAST(actual.occurred_at AS BIGINT)=expected.occurred_ns"}
	for _, column := range strings.Split(factColumns, ",")[1:] {
		conditions = append(conditions, "actual."+column+"=expected."+column)
	}
	return "WITH expected AS (SELECT * FROM (VALUES " + strings.Join(values, ",") + ") AS input(candidate,occurred_ns," + factColumns + ")) SELECT expected.candidate FROM expected JOIN fusion_execution_facts_v1 actual ON " + strings.Join(conditions, " AND ") + migrationFactScope(facts)
}

// 固定本批候选范围才能下推到目标扫描；VALUES JOIN自身不会产生存储层范围。
// 原始时间列用于裁剪；完整JOIN仍负责每条事实的精确纳秒身份和全部值校验。
func migrationFactScope(facts []observation.Fact) string {
	workspaces, executions := []string{}, []string{}
	seenWorkspaces, seenExecutions := map[string]bool{}, map[string]bool{}
	first, last := facts[0].At, facts[0].At
	for _, fact := range facts {
		if !seenWorkspaces[fact.WorkspaceID] {
			seenWorkspaces[fact.WorkspaceID] = true
			workspaces = append(workspaces, sqlLiteral(fact.WorkspaceID))
		}
		if !seenExecutions[fact.ExecutionID] {
			seenExecutions[fact.ExecutionID] = true
			executions = append(executions, sqlLiteral(fact.ExecutionID))
		}
		if fact.At.Before(first) {
			first = fact.At
		}
		if fact.At.After(last) {
			last = fact.At
		}
	}
	return " WHERE actual.workspace_id IN (" + strings.Join(workspaces, ",") + ") AND actual.execution_id IN (" + strings.Join(executions, ",") + ") AND actual.occurred_at>=" + sqlLiteral(first.UTC().Format(time.RFC3339Nano)) + " AND actual.occurred_at<=" + sqlLiteral(last.UTC().Format(time.RFC3339Nano))
}
