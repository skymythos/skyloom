package agentsservice

import (
	"context"
	"encoding/json"
	"errors"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5"
)

// journalSchema 保存每个 Run 最新的 Worker journal。fence 和 sequence 列是 CAS 的比较键。
const journalSchema = `
 CREATE TABLE IF NOT EXISTS cowork_run_journals(workspace_id text NOT NULL,run_id text NOT NULL,execution_generation bigint NOT NULL,runtime_generation bigint NOT NULL,
 writer_epoch bigint NOT NULL,sequence bigint NOT NULL,record jsonb NOT NULL,updated_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(workspace_id,run_id));`

// UpdateRunWithJournal 与 UpdateRun 相同，并在同一事务中保存 Worker 导出的 journal。
// 观察被忽略时 journal 也不写入；journal 的 CAS 拒绝时整个事务回滚，返回 ErrConflict。
func (s PostgresStore) UpdateRunWithJournal(ctx context.Context, run automation.Run, journal automation.RunJournal, expectedStatus string, expectedGeneration uint64) error {
	if runGeneration(run) != expectedGeneration {
		return ErrConflict
	}
	return s.updateRun(ctx, run, expectedStatus, expectedGeneration, false, &journal)
}

// GetJournal 返回 Run 最新保存的 journal。没有保存时返回 ErrNotFound。
func (s PostgresStore) GetJournal(ctx context.Context, workspace, id string) (automation.RunJournal, error) {
	return readJSON[automation.RunJournal](s.Pool.QueryRow(ctx, `SELECT record FROM cowork_run_journals WHERE workspace_id=$1 AND run_id=$2`, workspace, id))
}

// saveJournal 只接受按 (execution_generation, writer_epoch, sequence) 不旧于已存 journal 的 journal。
// 比较键相同而内容不同表示两个写入者冲突，返回 ErrConflict；内容相同时不写入。
func saveJournal(ctx context.Context, tx pgx.Tx, journal automation.RunJournal) error {
	raw, err := json.Marshal(journal)
	if err != nil {
		return err
	}
	value := journal.Run
	tag, err := tx.Exec(ctx, `INSERT INTO cowork_run_journals AS j(workspace_id,run_id,execution_generation,runtime_generation,writer_epoch,sequence,record,updated_at)
 VALUES($1,$2,$3,$4,$5,$6,$7,now()) ON CONFLICT(workspace_id,run_id) DO UPDATE SET execution_generation=excluded.execution_generation,runtime_generation=excluded.runtime_generation,
 writer_epoch=excluded.writer_epoch,sequence=excluded.sequence,record=excluded.record,updated_at=excluded.updated_at
 WHERE (j.execution_generation,j.writer_epoch,j.sequence)<(excluded.execution_generation,excluded.writer_epoch,excluded.sequence)`,
		value.WorkspaceID, value.RunID, value.ExecutionGeneration, value.RuntimeGeneration, value.WriterEpoch, value.Sequence, raw)
	if err != nil || tag.RowsAffected() == 1 {
		return err
	}
	var same bool
	err = tx.QueryRow(ctx, `SELECT execution_generation=$3 AND writer_epoch=$4 AND sequence=$5 AND record=$6::jsonb FROM cowork_run_journals WHERE workspace_id=$1 AND run_id=$2`,
		value.WorkspaceID, value.RunID, value.ExecutionGeneration, value.WriterEpoch, value.Sequence, raw).Scan(&same)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !same) {
		return ErrConflict
	}
	return err
}

// observeJournal 保存观察附带的 journal。没有 journal 时不写入。
func observeJournal(ctx context.Context, tx pgx.Tx, journal *automation.RunJournal) error {
	if journal == nil {
		return nil
	}
	return saveJournal(ctx, tx, *journal)
}
