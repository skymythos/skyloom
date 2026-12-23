package environmentconfig

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// flowRefsSQL 从流程定义 {body} 中只取出 flowReferences 需要的字段：名称、默认环境、节点 ID 和节点环境。
// 提示词等其他字段不离开数据库。
const flowRefsSQL = `jsonb_build_object('name',{body}->'name','environmentId',{body}->'environmentId','workGraph',
 jsonb_build_object('workNodes',(SELECT jsonb_agg(jsonb_build_object('id',n->'id','environmentId',n->'environmentId')) FROM jsonb_path_query({body},'$.workGraph.workNodes[*]') n)))`

// flowEnvironmentsSQL 列出流程定义 {body} 引用的环境：默认环境和节点上的环境。规则与 flowReferences.referenced 相同。
const flowEnvironmentsSQL = `SELECT jsonb_path_query({body},'$.environmentId') UNION ALL SELECT jsonb_path_query({body},'$.workGraph.workNodes[*].environmentId')`

// environmentFlows 选出草稿或最新已发布 revision 引用 $2 中某个环境的流程。引用指默认环境，
// 或者某个节点上的 environmentId。已删除的流程不算使用方。只返回 flowReferences 需要的字段。
var environmentFlows = strings.NewReplacer("{draft}", strings.ReplaceAll(flowRefsSQL, "{body}", "f.draft"), "{published}", strings.ReplaceAll(flowRefsSQL, "{body}", "f.published"),
	"{draftEnvironments}", strings.ReplaceAll(flowEnvironmentsSQL, "{body}", "f.draft"), "{publishedEnvironments}", strings.ReplaceAll(flowEnvironmentsSQL, "{body}", "f.published")).Replace(
	`WITH f AS (SELECT d.id,d.body AS draft,r.body->'definition' AS published FROM cowork_dag_definitions d
 LEFT JOIN LATERAL (SELECT body FROM cowork_dag_revisions WHERE workspace_id=d.workspace_id AND definition_id=d.id ORDER BY revision DESC LIMIT 1) r ON true
 WHERE d.workspace_id=$1 AND d.deleted_at IS NULL)
 SELECT f.id,{draft},CASE WHEN jsonb_typeof(f.published)='object' THEN {published} ELSE 'null'::jsonb END FROM f
 WHERE EXISTS (SELECT 1 FROM ({draftEnvironments} UNION ALL {publishedEnvironments}) e(v) WHERE e.v #>> '{}' = ANY($2))
 ORDER BY f.id`)

// flowReferences 是流程定义中引用环境的字段。这里只读这些字段，不依赖流程合同。
type flowReferences struct {
	Name          string `json:"name"`
	EnvironmentID string `json:"environmentId"`
	WorkGraph     struct {
		WorkNodes []struct {
			ID            string `json:"id"`
			EnvironmentID string `json:"environmentId"`
		} `json:"workNodes"`
	} `json:"workGraph"`
}

// stepsUsing 返回在 environmentID 中运行的节点。节点没有环境时沿用默认环境；
// 定义也没有默认环境时沿用 fallback，与准入的规则相同。
func (f flowReferences) stepsUsing(environmentID, fallback string) []string {
	defaultEnvironment := f.EnvironmentID
	if defaultEnvironment == "" {
		defaultEnvironment = fallback
	}
	steps := []string{}
	for _, node := range f.WorkGraph.WorkNodes {
		if node.EnvironmentID == environmentID || (node.EnvironmentID == "" && defaultEnvironment == environmentID) {
			steps = append(steps, node.ID)
		}
	}
	return steps
}

// referenced 返回定义引用的环境：默认环境和节点上的环境。规则与 environmentFlows 的条件相同。
func (f flowReferences) referenced() []string {
	out := []string{}
	if f.EnvironmentID != "" {
		out = append(out, f.EnvironmentID)
	}
	for _, node := range f.WorkGraph.WorkNodes {
		if node.EnvironmentID != "" {
			out = append(out, node.EnvironmentID)
		}
	}
	return out
}

// EnvironmentUsers 列出一个工作区中使用环境的流程。它实现 EnvironmentUsage。
// 查询放在环境配置的仓库中，所以环境服务不需要在进程装配时再接入 Cowork。
func (r *PostgresRepository) EnvironmentUsers(ctx context.Context, workspace, environmentID string) ([]EnvironmentUser, error) {
	users, err := r.WorkspaceEnvironmentUsers(ctx, workspace, []string{environmentID})
	if err != nil {
		return nil, err
	}
	return users[environmentID], nil
}

// WorkspaceEnvironmentUsers 一次列出工作区中 environmentIDs 各自的流程，键是环境 ID。
// 只查询一次，与环境数量无关。它实现 EnvironmentUsage。
func (r *PostgresRepository) WorkspaceEnvironmentUsers(ctx context.Context, workspace string, environmentIDs []string) (map[string][]EnvironmentUser, error) {
	out := map[string][]EnvironmentUser{}
	if err := r.flowUsers(ctx, workspace, environmentIDs, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *PostgresRepository) flowUsers(ctx context.Context, workspace string, environmentIDs []string, out map[string][]EnvironmentUser) error {
	var exists bool
	if err := r.pool.QueryRow(ctx, `SELECT to_regclass('cowork_dag_definitions') IS NOT NULL`).Scan(&exists); err != nil || !exists {
		return err
	}
	rows, err := r.pool.Query(ctx, environmentFlows, workspace, environmentIDs)
	if err != nil {
		return err
	}
	var id string
	var draftRaw, publishedRaw []byte
	_, err = pgx.ForEachRow(rows, []any{&id, &draftRaw, &publishedRaw}, func() error {
		draft, published, err := parseFlow(draftRaw, publishedRaw)
		if err != nil {
			return err
		}
		addFlowUsers(out, environmentIDs, id, draft, published)
		return nil
	})
	return err
}

func parseFlow(draftRaw, publishedRaw []byte) (flowReferences, *flowReferences, error) {
	var draft flowReferences
	var published *flowReferences
	if err := json.Unmarshal(draftRaw, &draft); err != nil {
		return draft, nil, err
	}
	err := json.Unmarshal(publishedRaw, &published)
	return draft, published, err
}

// addFlowUsers 把流程记为它引用的每个请求环境的使用方。
func addFlowUsers(out map[string][]EnvironmentUser, wanted []string, id string, draft flowReferences, published *flowReferences) {
	environments := draft.referenced()
	if published != nil {
		environments = append(environments, published.referenced()...)
	}
	slices.Sort(environments)
	for _, environmentID := range slices.Compact(environments) {
		if slices.Contains(wanted, environmentID) {
			out[environmentID] = append(out[environmentID], draft.user(id, published, environmentID))
		}
	}
}

// user 合并草稿和已发布版本中使用环境的节点。已发布版本没有默认环境时，
// 和准入一样沿用草稿的默认环境。
func (draft flowReferences) user(id string, published *flowReferences, environmentID string) EnvironmentUser {
	steps := draft.stepsUsing(environmentID, "")
	if published != nil {
		steps = append(steps, published.stepsUsing(environmentID, draft.EnvironmentID)...)
	}
	slices.Sort(steps)
	return EnvironmentUser{Kind: UserKindFlow, ID: id, Name: draft.Name, StepIDs: slices.Compact(steps)}
}
