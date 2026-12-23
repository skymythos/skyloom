package state

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"

	run "github.com/SkyMythos-ai/fusion-harness/contracts/execution/run/v1"
)

// ErrStaleImport 表示导入的 journal 不比本地 journal 新。
var ErrStaleImport = errors.New("imported execution journal is not newer than the local journal")

// ImportRun 写入另一个 Worker 导出的 journal，然后在同一事务中取得写入权。
// 它保留导入的 Sequence，所以 Control Plane 的 sequence 检查继续成立；
// 取得写入权使 WriterEpoch 加 1，旧 Worker 的写入因此被拒绝。
// 本地没有这个 Run，或本地 journal 按 (ExecutionGeneration, Sequence) 严格更旧时才写入。
// 重复导入同一 journal 返回当前状态，不再写入。
// 仍有写入者的 Run（running、canceling 或有 running Attempt）返回 ErrUnsafeRecovery。
func (s *Store) ImportRun(ctx context.Context, value run.Run) (run.Run, error) {
	if err := checkImport(value); err != nil {
		return run.Run{}, err
	}
	digest, err := journalDigest(value)
	if err != nil {
		return run.Run{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return run.Run{}, err
	}
	defer func() { _ = tx.Rollback() }()
	current, done, err := importedBefore(ctx, tx, value, digest)
	if err != nil || done {
		return current, err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return run.Run{}, err
	}
	// 本地旧行的事件可能有更大的序号；删除它们，取得写入权的事件才能使用导入序号之后的序号。
	for _, statement := range []struct {
		query string
		args  []any
	}{
		{"INSERT INTO run_journal_state(run_id,record_json) VALUES(?,?) ON CONFLICT(run_id) DO UPDATE SET record_json=excluded.record_json", []any{value.RunID, raw}},
		{"DELETE FROM run_journal_events WHERE run_id=? AND sequence>?", []any{value.RunID, value.Sequence}},
		{"INSERT INTO run_journal_imports(run_id,digest) VALUES(?,?) ON CONFLICT(run_id) DO UPDATE SET digest=excluded.digest", []any{value.RunID, digest}},
	} {
		if _, err = tx.ExecContext(ctx, statement.query, statement.args...); err != nil {
			return run.Run{}, err
		}
	}
	value.WriterEpoch++
	if err = saveJournalRun(ctx, tx, &value, "writer.acquired", "", nil); err != nil {
		return run.Run{}, err
	}
	return value, tx.Commit()
}

// checkImport 拒绝身份不完整的 journal 和仍有写入者的 journal。
func checkImport(value run.Run) error {
	if value.RunID == "" || value.WorkspaceID == "" || value.Kind == "" || value.PlanDigest == "" || value.ExecutionGeneration == 0 {
		return ErrRunConflict
	}
	if value.Status == "running" || value.Status == "canceling" {
		return ErrUnsafeRecovery
	}
	for _, attempt := range value.Attempts {
		if attempt.Status == "running" {
			return ErrUnsafeRecovery
		}
	}
	return nil
}

// importedBefore 比较导入的 journal 和本地 journal。done=true 表示不写入，返回本地状态。
func importedBefore(ctx context.Context, tx *sql.Tx, value run.Run, digest string) (run.Run, bool, error) {
	old, err := loadJournalRun(ctx, tx, value.RunID)
	if errors.Is(err, ErrExecutionNotFound) {
		return run.Run{}, false, nil
	}
	if err != nil {
		return run.Run{}, true, err
	}
	if old.WorkspaceID != value.WorkspaceID || old.Kind != value.Kind || old.PlanDigest != value.PlanDigest {
		return run.Run{}, true, ErrRunConflict
	}
	var prior string
	err = tx.QueryRowContext(ctx, "SELECT digest FROM run_journal_imports WHERE run_id=?", value.RunID).Scan(&prior)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return run.Run{}, true, err
	}
	if prior == digest {
		return old, true, nil
	}
	if !newerJournal(value, old) {
		return run.Run{}, true, ErrStaleImport
	}
	return run.Run{}, false, nil
}

// newerJournal 报告 value 是否按 (ExecutionGeneration, Sequence) 严格新于 old。
func newerJournal(value, old run.Run) bool {
	if value.ExecutionGeneration > old.ExecutionGeneration {
		return true
	}
	return value.ExecutionGeneration == old.ExecutionGeneration && value.Sequence > old.Sequence
}

func journalDigest(value run.Run) (string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
