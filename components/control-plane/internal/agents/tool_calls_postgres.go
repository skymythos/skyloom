package agentsservice

import (
	"context"
	"encoding/json"
	"strconv"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

const toolTraceSchema = `
CREATE TABLE IF NOT EXISTS automation_tool_calls (
 position bigserial NOT NULL,workspace_id text NOT NULL,run_id text NOT NULL,id text NOT NULL,
 runtime_generation bigint NOT NULL,sequence bigint NOT NULL,node_id text NOT NULL,attempt_id text NOT NULL,body jsonb NOT NULL,
 PRIMARY KEY(workspace_id,run_id,id));
CREATE INDEX IF NOT EXISTS automation_tool_calls_page ON automation_tool_calls(workspace_id,run_id,position);
CREATE INDEX IF NOT EXISTS automation_tool_calls_sync ON automation_tool_calls(workspace_id,run_id,runtime_generation,sequence);
CREATE TABLE IF NOT EXISTS automation_tool_content_access (
 workspace_id text NOT NULL,run_id text NOT NULL,call_id text NOT NULL,subject_id text NOT NULL,read_at timestamptz NOT NULL DEFAULT now());
`

// ToolCursor 返回已提交的最大修订号；空 Sandbox 代次从零开始同步。
func (s PostgresStore) ToolCursor(ctx context.Context, workspace, id string, runtime uint64) (uint64, error) {
	var seq uint64
	err := s.Pool.QueryRow(ctx, `SELECT COALESCE(MAX(sequence),0) FROM automation_tool_calls WHERE workspace_id=$1 AND run_id=$2 AND runtime_generation=$3`, workspace, id, runtime).Scan(&seq)
	return seq, err
}

// SaveToolCalls 与 Run 锁共用事务边界，旧执行代次不能在恢复后继续写记录。
// 同一修订重传不改变数据；任一写入失败整页回滚，下一次仍从原游标读取。
func (s PostgresStore) SaveToolCalls(ctx context.Context, observed automation.Run, calls []automation.ToolCall) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	current, err := readJSON[automation.Run](tx.QueryRow(ctx, `SELECT body FROM cowork_dag_runs WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, observed.WorkspaceID, observed.ID))
	if err != nil {
		return err
	}
	if !sameExecution(current, observed) || current.RuntimeGeneration > observed.RuntimeGeneration || current.WriterEpoch > observed.WriterEpoch {
		return ErrConflict
	}
	for _, call := range calls {
		raw, err := json.Marshal(call)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO automation_tool_calls(workspace_id,run_id,id,runtime_generation,sequence,node_id,attempt_id,body) VALUES($1,$2,$3,$4,$5,$6,$7,$8)
  ON CONFLICT(workspace_id,run_id,id) DO UPDATE SET sequence=excluded.sequence,body=excluded.body
  WHERE automation_tool_calls.runtime_generation=excluded.runtime_generation AND automation_tool_calls.sequence<excluded.sequence`, observed.WorkspaceID, observed.ID, call.ID, call.RuntimeGeneration, call.Sequence, call.NodeID, call.AttemptID, raw)
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// ListToolCalls 按首次入库位置翻页，并在数据库查询中排除工具正文。
func (s PostgresStore) ListToolCalls(ctx context.Context, workspace, id, node, attempt string, after int64) (automation.ToolCallPage, error) {
	page := automation.ToolCallPage{Items: []automation.ToolCall{}}
	rows, err := s.Pool.Query(ctx, `SELECT position,body-'input'-'output' FROM automation_tool_calls WHERE workspace_id=$1 AND run_id=$2 AND position>$3 AND ($4='' OR node_id=$4) AND ($5='' OR attempt_id=$5) ORDER BY position LIMIT 101`, workspace, id, after, node, attempt)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	last := after
	for rows.Next() {
		if len(page.Items) == 100 {
			page.NextCursor = strconv.FormatInt(last, 10)
			break
		}
		var raw []byte
		if err = rows.Scan(&last, &raw); err != nil {
			return page, err
		}
		var call automation.ToolCall
		if err = json.Unmarshal(raw, &call); err != nil {
			return page, err
		}
		page.Items = append(page.Items, call)
	}
	return page, rows.Err()
}

// ReadToolCall 在返回正文前提交访问审计；审计失败时不返回内容。
func (s PostgresStore) ReadToolCall(ctx context.Context, workspace, id, call, subject string) (automation.ToolCall, error) {
	_, err := s.Pool.Exec(ctx, `INSERT INTO automation_tool_content_access(workspace_id,run_id,call_id,subject_id) VALUES($1,$2,$3,$4)`, workspace, id, call, subject)
	if err != nil {
		return automation.ToolCall{}, err
	}
	return readJSON[automation.ToolCall](s.Pool.QueryRow(ctx, `SELECT body FROM automation_tool_calls WHERE workspace_id=$1 AND run_id=$2 AND id=$3`, workspace, id, call))
}
