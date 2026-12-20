package agentsservice

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresReadModelPlansUseRunIndexes 在有数据的表上检查运行列表和流程摘要的计划使用新索引。
func TestPostgresReadModelPlansUseRunIndexes(t *testing.T) {
	store := coworkTestStore(t)
	for i := range 30 {
		saveFlowRevisions(t, store, fmt.Sprintf("flow-%d", i), "Flow", 1)
	}
	if _, err := store.Pool.Exec(t.Context(), `INSERT INTO cowork_dag_runs(workspace_id,id,created_by,idempotency_key,request_digest,status,body)
 SELECT CASE WHEN g%4=0 THEN 'w2' ELSE 'w' END,'run-'||g,'member','key-'||g,'digest',CASE WHEN g%7=0 THEN 'failed' ELSE 'succeeded' END,
  jsonb_build_object('id','run-'||g,'definitionId','flow-'||(g%30),'status','succeeded','createdAt',to_char(timestamp '2026-01-01'+g*interval '1 second','YYYY-MM-DD"T"HH24:MI:SS"Z"'))
 FROM generate_series(1,40000) g`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool.Exec(t.Context(), `ANALYZE cowork_dag_runs`); err != nil {
		t.Fatal(err)
	}
	cursor := &RunCursor{CreatedAt: "2026-01-01T05:00:00Z", ID: "run-18000"}
	for _, tc := range []struct {
		name, index string
		query       RunQuery
	}{
		{"workspace", "cowork_dag_runs_created", RunQuery{WorkspaceID: "w", Limit: MaxRunPage}},
		{"workspace page", "cowork_dag_runs_created", RunQuery{WorkspaceID: "w", Limit: MaxRunPage, Before: cursor, Statuses: []string{"failed"}}},
		{"definition", "cowork_dag_runs_definition_created", RunQuery{WorkspaceID: "w", DefinitionID: "flow-10", Limit: MaxRunPage}},
		{"definition page", "cowork_dag_runs_definition_created", RunQuery{WorkspaceID: "w", DefinitionID: "flow-10", Limit: MaxRunPage, Before: cursor}},
	} {
		sql, args := runListSQL(tc.query)
		requirePlanUses(t, store, tc.name, tc.index, sql, args...)
	}
	requirePlanUses(t, store, "flow overview", "cowork_dag_runs_definition_created", flowOverviewQuery, "w")
}

// requirePlanUses 输出计划，并要求计划使用 index。
func requirePlanUses(t *testing.T, store PostgresStore, name, index, sql string, args ...any) {
	t.Helper()
	rows, err := store.Pool.Query(t.Context(), "EXPLAIN "+sql, args...)
	if err != nil {
		t.Fatal(name, err)
	}
	lines := []string{}
	for rows.Next() {
		var line string
		if err = rows.Scan(&line); err != nil {
			t.Fatal(name, err)
		}
		lines = append(lines, line)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(name, err)
	}
	plan := strings.Join(lines, "\n")
	t.Logf("%s plan:\n%s", name, plan)
	if !strings.Contains(plan, index) {
		t.Fatalf("%s plan does not use %s:\n%s", name, index, plan)
	}
}
