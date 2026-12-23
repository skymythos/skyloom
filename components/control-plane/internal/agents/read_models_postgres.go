package agentsservice

import (
	"context"
	"fmt"
	"strings"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// runListIndexes 支撑运行列表和流程摘要的最近运行：按创建时间倒序读取一个 Workspace
// 或一个流程的运行。id 是同一时间的次序，游标用它定位。迁移可以重复执行。
const runListIndexes = `
 CREATE INDEX IF NOT EXISTS cowork_dag_runs_created ON cowork_dag_runs(workspace_id,(body->>'createdAt') DESC,id DESC);
 CREATE INDEX IF NOT EXISTS cowork_dag_runs_definition_created ON cowork_dag_runs(workspace_id,(body->>'definitionId'),(body->>'createdAt') DESC,id DESC);`

// flowOverviewQuery 用 LATERAL 取每个流程最新的 revision 和最新的正式运行。
// 表中没有保存时间列，所以旧草稿没有 updatedAt 或只有 Go 零时间时返回 null，读取后省略这个字段。
const flowOverviewQuery = `WITH stats AS (
 SELECT body->>'definitionId' AS definition_id,COUNT(*) AS total_runs,
 COUNT(*) FILTER (WHERE status IN ('succeeded','failed','canceled')) AS completed_runs,
 COUNT(*) FILTER (WHERE status='succeeded') AS succeeded_runs
 FROM cowork_dag_runs WHERE workspace_id=$1 AND NOT COALESCE((body->>'trial')::boolean,false) GROUP BY body->>'definitionId')
 SELECT jsonb_build_object('id',d.id,'name',COALESCE(d.body->'name','""'),'description',COALESCE(d.body->'description','""'),
 'paused',d.paused,'draftRevision',d.revision,'createdBy',COALESCE(d.body->>'createdBy',''),'trigger',d.body->'trigger',
 'updatedAt',CASE WHEN d.body->>'updatedAt' ~ '^\d{4}-' AND d.body->>'updatedAt' NOT LIKE '0001-%' THEN d.body->'updatedAt' END,
 'publishedRevision',v.revision,'publishedAt',v.published_at,
 'statistics',jsonb_build_object('totalRuns',COALESCE(s.total_runs,0),'completedRuns',COALESCE(s.completed_runs,0),'succeededRuns',COALESCE(s.succeeded_runs,0)),
 'lastRun',CASE WHEN l.id IS NULL THEN NULL ELSE jsonb_build_object('id',l.id,'status',l.status,'createdAt',l.created_at) END)
 FROM cowork_dag_definitions d
 LEFT JOIN stats s ON s.definition_id=d.id
 LEFT JOIN LATERAL (SELECT revision,body->'publishedAt' AS published_at FROM cowork_dag_revisions
  WHERE workspace_id=d.workspace_id AND definition_id=d.id ORDER BY revision DESC LIMIT 1) v ON true
 LEFT JOIN LATERAL (SELECT id,status,body->'createdAt' AS created_at FROM cowork_dag_runs
  WHERE workspace_id=d.workspace_id AND body->>'definitionId'=d.id AND NOT COALESCE((body->>'trial')::boolean,false)
  ORDER BY body->>'createdAt' DESC,id DESC LIMIT 1) l ON true
 WHERE d.workspace_id=$1 AND d.deleted_at IS NULL ORDER BY d.id`

// ListFlowOverviews 用一条查询返回未删除流程的摘要。
func (s PostgresStore) ListFlowOverviews(ctx context.Context, workspace string) ([]FlowOverview, error) {
	rows, err := s.Pool.Query(ctx, flowOverviewQuery, workspace)
	if err != nil {
		return nil, err
	}
	return listJSON[FlowOverview](rows)
}

// runListColumn 去掉节点和输入，并补上流程名称和结论。名称先用 Run 冻结的名称，
// 没有冻结名称的旧 Run 再用定义当前的名称。
const runListColumn = `(r.body - 'nodes' - 'inputs' - 'userMessage' - 'observations' - 'activeMillis' - 'usage') || jsonb_build_object('nodes','[]'::jsonb,'inputs','{}'::jsonb,
 'definitionName',COALESCE(NULLIF(r.body->>'definitionName',''),d.body->>'name',''),'conclusion',` + runConclusion + `)`

// nodeFinishedMillis 与 Console 的 finishedAt(node) 相同：毫秒时间戳，多余的小数位截断，
// 与 Date.parse 相同；缺少、为空或以 "0001-" 开头（Go 零时间）时为 0。
// Go 写入的时间总是 RFC 3339 格式。其他格式也按 0 处理，这样一个坏值不会让整页读取失败。
const nodeFinishedMillis = `CASE WHEN n->>'finishedAt' ~ '^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:\d\d)$'
  AND n->>'finishedAt' NOT LIKE '0001-%' AND n->>'finishedAt' NOT LIKE '0000-%'
 THEN round(extract(epoch FROM regexp_replace(n->>'finishedAt','(\.\d{3})\d+','\1')::timestamptz)*1000) ELSE 0 END`

// runConclusion 取出列表结论文本，不读出节点。
// 失败或取消时返回 null：列表没有节点，页面改用失败原因，不再把更早成功步骤的 result 当成结论。
// 其他状态复刻 Console 的 conclusionText：
//   - 只有 status 是 succeeded、output.result 是 JSON 字符串的节点参加，空字符串也算；
//   - finishedAt 按 nodeFinishedMillis 比较，晚的优先；
//   - 时间相同时 id 较大的优先，按字节比较；id 也相同时数组中靠前的优先；
//   - 没有参加的节点时为 null。
const runConclusion = `CASE WHEN r.status IN ('failed','canceled') THEN NULL ELSE (SELECT n#>'{output,result}'
 FROM jsonb_array_elements(CASE jsonb_typeof(r.body->'nodes') WHEN 'array' THEN r.body->'nodes' ELSE '[]'::jsonb END) WITH ORDINALITY e(n,i)
 WHERE n->>'status'='succeeded' AND jsonb_typeof(n#>'{output,result}')='string'
 ORDER BY ` + nodeFinishedMillis + ` DESC,COALESCE(n->>'id','') COLLATE "C" DESC,i LIMIT 1) END`

// ListRuns 返回运行列表的一页。它多读一行，用来判断是否还有下一页。
func (s PostgresStore) ListRuns(ctx context.Context, query RunQuery) (RunPage, error) {
	sql, args := runListSQL(query)
	rows, err := s.Pool.Query(ctx, sql, args...)
	if err != nil {
		return RunPage{}, err
	}
	runs, err := listJSON[RunListItem](rows)
	if err != nil {
		return RunPage{}, err
	}
	for i := range runs {
		runs[i].ExecutionGeneration = runGeneration(runs[i].Run)
	}
	return runPage(runs, query.Limit), nil
}

// runListSQL 只加入请求中出现的条件，所以每种组合都得到使用索引的计划。
// 条件是常量文本，值都用参数传入。
func runListSQL(query RunQuery) (string, []any) {
	args := []any{query.WorkspaceID}
	clauses := []string{"r.workspace_id=$1"}
	add := func(clause string, values ...any) {
		positions := make([]any, len(values))
		for i, value := range values {
			args = append(args, value)
			positions[i] = len(args)
		}
		clauses = append(clauses, fmt.Sprintf(clause, positions...))
	}
	if query.DefinitionID != "" {
		add("r.body->>'definitionId'=$%d", query.DefinitionID)
	} else if len(query.AllowedDefinitionIDs) > 0 {
		add("r.body->>'definitionId'=ANY($%d)", query.AllowedDefinitionIDs)
	}
	if len(query.Statuses) > 0 {
		add("r.status=ANY($%d)", query.Statuses)
	}
	if query.Before != nil {
		add("(r.body->>'createdAt',r.id)<($%d,$%d)", query.Before.CreatedAt, query.Before.ID)
	}
	args = append(args, query.Limit+1)
	sql := "SELECT " + runListColumn + " FROM cowork_dag_runs r LEFT JOIN cowork_dag_definitions d ON d.workspace_id=r.workspace_id AND d.id=r.body->>'definitionId' WHERE " +
		strings.Join(clauses, " AND ") + fmt.Sprintf(" ORDER BY r.body->>'createdAt' DESC,r.id DESC LIMIT $%d", len(args))
	return sql, args
}

// runPage 截取 limit 条运行。多读到的一行说明还有下一页，游标指向本页最后一项。
func runPage(runs []RunListItem, limit int) RunPage {
	if len(runs) <= limit {
		return RunPage{Runs: runs}
	}
	runs = runs[:limit]
	last := runs[len(runs)-1]
	return RunPage{Runs: runs, NextCursor: EncodeRunCursor(RunCursor{CreatedAt: createdAtText(last.Run), ID: last.ID})}
}

// createdAtText 返回与 body->>'createdAt' 相同的文本：Run 写入时由 encoding/json 编码。
func createdAtText(run automation.Run) string {
	raw, _ := run.CreatedAt.MarshalJSON()
	return strings.Trim(string(raw), `"`)
}

// waitStepName 从 Run 冻结的 revision 取等待节点的名称：试运行按摘要读取试运行表，
// 其他 Run 按版本号读取已发布的表。取不到时为空。
const waitStepName = `COALESCE((SELECT n->>'name' FROM (
  SELECT body FROM cowork_dag_revisions WHERE NOT COALESCE((r.body->>'trial')::boolean,false) AND workspace_id=r.workspace_id AND definition_id=r.body->>'definitionId' AND revision=(r.body->>'revision')::bigint
  UNION ALL
  SELECT body FROM cowork_dag_trial_revisions WHERE COALESCE((r.body->>'trial')::boolean,false) AND workspace_id=r.workspace_id AND definition_id=r.body->>'definitionId' AND digest=r.body->>'digest'
 ) f, jsonb_array_elements(COALESCE(f.body#>'{definition,workGraph,workNodes}','[]'::jsonb)) n WHERE n->>'id'=w.node_id LIMIT 1),'')`
