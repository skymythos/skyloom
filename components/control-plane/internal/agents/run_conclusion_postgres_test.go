package agentsservice

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// conclusionCase 是 Console conclusionText 测试也读取的一个用例。
type conclusionCase struct {
	Name       string          `json:"name"`
	Nodes      json.RawMessage `json:"nodes"`
	Conclusion *string         `json:"conclusion"`
}

// readConclusionCases 读取前后端共用的结论用例。
func readConclusionCases(t *testing.T) []conclusionCase {
	t.Helper()
	raw, err := os.ReadFile("../../../../contracts/automation/v1/testdata/run-conclusion.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []conclusionCase
	if err = json.Unmarshal(raw, &cases); err != nil || len(cases) == 0 {
		t.Fatal(cases, err)
	}
	return cases
}

// TestPostgresRunListConclusionMatchesConsoleRule 把共用用例的节点原样写入 Run，
// 检查 run-list 的 SQL 选出的结论与 Console conclusionText 的期望值相同。
func TestPostgresRunListConclusionMatchesConsoleRule(t *testing.T) {
	store := coworkTestStore(t)
	cases := readConclusionCases(t)
	want := map[string]*string{}
	for i, c := range cases {
		id := fmt.Sprintf("case-%02d", i)
		createReadModelRun(t, store, automation.Run{ID: id, DefinitionID: "flow"}, time.Duration(i)*time.Second)
		if _, err := store.Pool.Exec(t.Context(), `UPDATE cowork_dag_runs SET body=jsonb_set(body,'{nodes}',$1::jsonb) WHERE id=$2`, string(c.Nodes), id); err != nil {
			t.Fatal(c.Name, err)
		}
		want[id] = c.Conclusion
	}
	for id, update := range map[string]string{"null-nodes": `jsonb_set(body,'{nodes}','null')`, "missing-nodes": `body-'nodes'`} {
		createReadModelRun(t, store, automation.Run{ID: id, DefinitionID: "flow"}, time.Hour)
		if _, err := store.Pool.Exec(t.Context(), `UPDATE cowork_dag_runs SET body=`+update+` WHERE id=$1`, id); err != nil {
			t.Fatal(id, err)
		}
		want[id] = nil
	}
	page, err := store.ListRuns(t.Context(), RunQuery{WorkspaceID: "w", Limit: MaxRunPage})
	if err != nil || len(page.Runs) != len(want) {
		t.Fatal(len(page.Runs), err)
	}
	for _, item := range page.Runs {
		if len(item.Nodes) != 0 {
			t.Fatal("list item carries nodes", item.ID)
		}
		if got, expected := conclusionLabel(item.ConclusionText), conclusionLabel(want[item.ID]); got != expected {
			t.Errorf("%s: conclusion = %s, want %s", caseName(cases, item.ID), got, expected)
		}
	}
}

// TestPostgresRunListHidesEarlierSuccessWhenStopped 检查失败或取消的运行不把更早成功步骤的 result 当成列表结论。
func TestPostgresRunListHidesEarlierSuccessWhenStopped(t *testing.T) {
	store := coworkTestStore(t)
	nodes := `[{"id":"collect","status":"succeeded","attempt":1,"output":{"result":"ACCEPT_COLLECTED_12"},"finishedAt":"2026-10-13T08:00:01Z"},{"id":"summarize","status":"failed","attempt":1,"error":"502","finishedAt":"2026-10-13T08:00:09Z"}]`
	for i, status := range []string{"failed", "canceled", "succeeded"} {
		createReadModelRun(t, store, automation.Run{ID: status, DefinitionID: "flow", Status: status, Failure: "node_failed:summarize"}, time.Duration(i)*time.Second)
		if _, err := store.Pool.Exec(t.Context(), `UPDATE cowork_dag_runs SET body=jsonb_set(body,'{nodes}',$1::jsonb) WHERE id=$2`, nodes, status); err != nil {
			t.Fatal(status, err)
		}
	}
	page, err := store.ListRuns(t.Context(), RunQuery{WorkspaceID: "w", Limit: MaxRunPage})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*string{}
	for _, item := range page.Runs {
		got[item.ID] = item.ConclusionText
	}
	if got["failed"] != nil || got["canceled"] != nil {
		t.Fatalf("stopped runs kept an earlier success: failed=%s canceled=%s", conclusionLabel(got["failed"]), conclusionLabel(got["canceled"]))
	}
	if got["succeeded"] == nil || *got["succeeded"] != "ACCEPT_COLLECTED_12" {
		t.Fatalf("succeeded conclusion = %s", conclusionLabel(got["succeeded"]))
	}
}

// conclusionLabel 把可空的结论写成便于比较的文本，区分 null 和空字符串。
func conclusionLabel(value *string) string {
	if value == nil {
		return "null"
	}
	return fmt.Sprintf("%q", *value)
}

func caseName(cases []conclusionCase, id string) string {
	var i int
	if _, err := fmt.Sscanf(id, "case-%d", &i); err != nil || i >= len(cases) {
		return id
	}
	return cases[i].Name
}
