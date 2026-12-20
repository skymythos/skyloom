package observability

import (
	"context"
	"errors"
	"strconv"
	"time"
)

// FlowCosts 是正式运行的已知费用小计；Runs 用于发现过期或尚未上报的运行。
type FlowCosts struct {
	Runs, CostMicros, UnknownRuns int64
}

const flowExecutionsDDL = `CREATE TABLE IF NOT EXISTS fusion_flow_executions_v1 (
 created_at TIMESTAMP(9) NOT NULL TIME INDEX,
 workspace_id STRING NOT NULL, execution_id STRING NOT NULL, definition_id STRING,
 PRIMARY KEY (workspace_id,execution_id)
) ENGINE=mito WITH (append_mode='false',merge_mode='last_row',ttl='90d',skip_wal='false')`

// EnsureFlowFacts 初始化流程归属索引；它只保存维度，不复制费用汇总。
func (s *GreptimeFacts) EnsureFlowFacts(ctx context.Context) error {
	_, err := s.sql(ctx, flowExecutionsDDL)
	return err
}

// WriteFlowExecution 按固定创建时间幂等记录正式运行的归属；试运行不调用此方法。
func (s *GreptimeFacts) WriteFlowExecution(ctx context.Context, workspace, execution, definition string, created time.Time) error {
	if workspace == "" || execution == "" || definition == "" || created.IsZero() {
		return errors.New("invalid flow execution scope")
	}
	_, err := s.sql(ctx, `INSERT INTO fusion_flow_executions_v1 (created_at,workspace_id,execution_id,definition_id) VALUES (`+
		sqlLiteral(created.UTC().Format(time.RFC3339Nano))+","+sqlLiteral(workspace)+","+sqlLiteral(execution)+","+sqlLiteral(definition)+")")
	return err
}

// ReadFlowCosts 一次查询按流程汇总工作区的费用，复用单次执行的去重及完整性规则。
// 返回行数只随流程数增长；不将全部 Run ID 或调用明细传回控制面。
func (s *GreptimeFacts) ReadFlowCosts(ctx context.Context, workspace string) (map[string]FlowCosts, error) {
	if workspace == "" {
		return nil, errors.New("invalid flow cost scope")
	}
	rows, err := s.sql(ctx, flowCostsSQL(workspace))
	if err != nil {
		return nil, err
	}
	result := make(map[string]FlowCosts, len(rows))
	for _, row := range rows {
		var value FlowCosts
		for name, target := range map[string]*int64{"runs": &value.Runs, "cost_micros": &value.CostMicros, "unknown_runs": &value.UnknownRuns} {
			n, err := strconv.ParseInt(row[name], 10, 64)
			if err != nil || n < 0 {
				return nil, errors.New("invalid flow cost aggregate")
			}
			*target = n
		}
		result[row["definition_id"]] = value
	}
	return result, nil
}

func flowCostsSQL(workspace string) string {
	return `WITH flow_runs AS (SELECT execution_id,definition_id FROM fusion_flow_executions_v1 WHERE workspace_id=` + sqlLiteral(workspace) + `),
 source AS (SELECT ` + factColumns + ` FROM fusion_execution_facts_v1 WHERE workspace_id=` + sqlLiteral(workspace) + ` AND execution_id IN (SELECT execution_id FROM flow_runs))` + selectedFactsSQL + `,
 execution_costs AS (SELECT execution_id,SUM(cost_micros) AS cost_micros,SUM(unknown_call_costs) AS unknown_costs FROM scoped GROUP BY execution_id)
 SELECT r.definition_id,COUNT(*) AS runs,SUM(COALESCE(c.cost_micros,0)) AS cost_micros,
 SUM(CASE WHEN t.complete=true AND t.cost_covered=true AND COALESCE(c.unknown_costs,0)=0 THEN 0 ELSE 1 END) AS unknown_runs
 FROM flow_runs r LEFT JOIN execution_costs c ON r.execution_id=c.execution_id
 LEFT JOIN timing t ON r.execution_id=t.execution_id AND t.position=1 GROUP BY r.definition_id`
}
