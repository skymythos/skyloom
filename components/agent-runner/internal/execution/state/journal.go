package state

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	run "github.com/SkyMythos-ai/fusion-harness/contracts/execution/run/v1"
)

var errJournalUnchanged = errors.New("journal transition already applied")

var ErrStaleWriter = errors.New("execution writer fence is stale")
var ErrRunConflict = errors.New("execution run identity or command conflicts")
var ErrUnsafeRecovery = errors.New("execution has attempts that cannot safely replay")

type ProjectRun func(run.Run) (json.RawMessage, error)

func (s *Store) initializeJournal(ctx context.Context) error {
	for _, query := range []string{
		`CREATE TABLE IF NOT EXISTS run_tool_calls (run_id TEXT NOT NULL,id TEXT NOT NULL,runtime_generation INTEGER NOT NULL,sequence INTEGER NOT NULL,body BLOB NOT NULL,PRIMARY KEY(run_id,id))`,
		`CREATE INDEX IF NOT EXISTS run_tool_calls_sync ON run_tool_calls(run_id,runtime_generation,sequence)`,
		`CREATE TABLE IF NOT EXISTS run_journal_state (run_id TEXT PRIMARY KEY, record_json BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS run_journal_events (run_id TEXT NOT NULL, sequence INTEGER NOT NULL, event_json BLOB NOT NULL, PRIMARY KEY(run_id,sequence))`,
		`CREATE TABLE IF NOT EXISTS command_receipts (scope TEXT NOT NULL,idempotency_key TEXT NOT NULL,fingerprint TEXT NOT NULL,snapshot_json BLOB NOT NULL,generation INTEGER NOT NULL,PRIMARY KEY(scope,idempotency_key))`,
		`CREATE TABLE IF NOT EXISTS run_journal_imports (run_id TEXT PRIMARY KEY, digest TEXT NOT NULL)`,
	} {
		if _, err := s.db.ExecContext(ctx, query); err != nil {
			return err
		}
	}
	return nil
}

func loadJournalRun(ctx context.Context, tx *sql.Tx, id string) (run.Run, error) {
	var raw []byte
	if err := tx.QueryRowContext(ctx, "SELECT record_json FROM run_journal_state WHERE run_id=?", id).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return run.Run{}, ErrExecutionNotFound
		}
		return run.Run{}, err
	}
	var value run.Run
	err := json.Unmarshal(raw, &value)
	return value, err
}

func saveJournalRun(ctx context.Context, tx *sql.Tx, value *run.Run, eventType, attemptID string, project ProjectRun) error {
	value.Sequence++
	if project != nil {
		projection, err := project(*value)
		if err != nil {
			return err
		}
		value.Projection = projection
	}
	// 恢复命令回执与代次转换同事务冻结；后续运行不能改写旧命令的响应。
	if eventType == "run.recovered" {
		if value.CommandProjections == nil {
			value.CommandProjections = map[string]json.RawMessage{}
		}
		for command, generation := range value.Commands {
			if generation == value.ExecutionGeneration && value.CommandProjections[command] == nil {
				value.CommandProjections[command] = append(json.RawMessage(nil), value.Projection...)
			}
		}
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO run_journal_state(run_id,record_json) VALUES(?,?) ON CONFLICT(run_id) DO UPDATE SET record_json=excluded.record_json", value.RunID, raw); err != nil {
		return err
	}
	event, err := json.Marshal(run.Event{Sequence: value.Sequence, Fence: value.Fence, Type: eventType, AttemptID: attemptID, At: time.Now().UTC()})
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO run_journal_events(run_id,sequence,event_json) VALUES(?,?,?)", value.RunID, value.Sequence, event)
	return err
}

// EnsureRun 幂等导入既有身份，摘要或Workspace冲突直接拒绝，不创建第二次运行。
func (s *Store) EnsureRun(ctx context.Context, value run.Run) (run.Run, error) {
	if value.RunID == "" || value.WorkspaceID == "" || value.Kind == "" || value.PlanDigest == "" {
		return run.Run{}, ErrRunConflict
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return run.Run{}, err
	}
	defer tx.Rollback()
	old, err := loadJournalRun(ctx, tx, value.RunID)
	if err == nil {
		if old.WorkspaceID != value.WorkspaceID || old.Kind != value.Kind || old.PlanDigest != value.PlanDigest {
			return run.Run{}, ErrRunConflict
		}
		return old, nil
	}
	if !errors.Is(err, ErrExecutionNotFound) {
		return run.Run{}, err
	}
	if value.ExecutionGeneration == 0 {
		value.ExecutionGeneration = 1
	}
	if value.RuntimeGeneration == 0 {
		value.RuntimeGeneration = 1
	}
	value.Sequence = 0
	if err = saveJournalRun(ctx, tx, &value, "run.accepted", "", nil); err != nil {
		return run.Run{}, err
	}
	if err = tx.Commit(); err != nil {
		return run.Run{}, err
	}
	return value, nil
}

func (s *Store) GetRun(ctx context.Context, id string) (run.Run, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return run.Run{}, err
	}
	defer tx.Rollback()
	return loadJournalRun(ctx, tx, id)
}
func (s *Store) ListRuns(ctx context.Context, kind string) ([]run.Run, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT record_json FROM run_journal_state")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []run.Run
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		var value run.Run
		if err = json.Unmarshal(raw, &value); err != nil {
			return nil, err
		}
		if kind == "" || value.Kind == kind {
			result = append(result, value)
		}
	}
	return result, rows.Err()
}

// AcquireWriter 在事务内换代；所有旧进程的完成和事件均因 WriterEpoch 不符而拒绝。
func (s *Store) AcquireWriter(ctx context.Context, id string, expectedGeneration, runtimeGeneration uint64) (run.Fence, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return run.Fence{}, err
	}
	defer tx.Rollback()
	value, err := loadJournalRun(ctx, tx, id)
	if err != nil {
		return run.Fence{}, err
	}
	if value.ExecutionGeneration != expectedGeneration || runtimeGeneration < value.RuntimeGeneration {
		return run.Fence{}, ErrStaleWriter
	}
	value.WriterEpoch++
	value.RuntimeGeneration = runtimeGeneration
	if err = saveJournalRun(ctx, tx, &value, "writer.acquired", "", nil); err != nil {
		return run.Fence{}, err
	}
	if err = tx.Commit(); err != nil {
		return run.Fence{}, err
	}
	return value.Fence, nil
}

func checkFence(value run.Run, fence run.Fence) error {
	if value.Fence != fence {
		return ErrStaleWriter
	}
	return nil
}
func (s *Store) mutateRun(ctx context.Context, fence run.Fence, eventType string, project ProjectRun, change func(*run.Run) (string, error)) (run.Run, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return run.Run{}, err
	}
	defer tx.Rollback()
	value, err := loadJournalRun(ctx, tx, fence.RunID)
	if err != nil {
		return run.Run{}, err
	}
	if err = checkFence(value, fence); err != nil {
		return run.Run{}, err
	}
	id, err := change(&value)
	if errors.Is(err, errJournalUnchanged) {
		return value, nil
	}
	if err != nil {
		return run.Run{}, err
	}
	if err = saveJournalRun(ctx, tx, &value, eventType, id, project); err != nil {
		return run.Run{}, err
	}
	if err = tx.Commit(); err != nil {
		return run.Run{}, err
	}
	return value, nil
}

// BeginAttempt 先持久分配身份和started证据；返回错误时调用方不得进入Executor。
func (s *Store) BeginAttempt(ctx context.Context, fence run.Fence, nodeID, model string, project ProjectRun) (run.Attempt, error) {
	var attempt run.Attempt
	_, err := s.mutateRun(ctx, fence, "attempt.started", project, func(value *run.Run) (string, error) {
		if value.Status != "running" {
			return "", ErrRunConflict
		}
		number := 1
		for _, old := range value.Attempts {
			if old.NodeID == nodeID {
				if old.Status == "running" || old.Status == "unknown" || (old.Status == "succeeded" && old.Generation == fence.ExecutionGeneration) {
					return "", ErrRunConflict
				}
				if old.Number >= number {
					number = old.Number + 1
				}
			}
		}
		attempt = run.Attempt{RunID: fence.RunID, ID: AttemptID(fence.RunID, nodeID, number), NodeID: nodeID, Number: number, Generation: fence.ExecutionGeneration, Status: "running", Model: model, StartedAt: time.Now().UTC()}
		value.Attempts = append(value.Attempts, attempt)
		return attempt.ID, nil
	})
	return attempt, err
}

func (s *Store) FinishAttempt(ctx context.Context, fence run.Fence, id, status string, output json.RawMessage, detail string, project ProjectRun) (run.Run, error) {
	if status != "succeeded" && status != "failed" && status != "canceled" {
		return run.Run{}, ErrRunConflict
	}
	return s.mutateRun(ctx, fence, "attempt."+status, project, func(value *run.Run) (string, error) {
		for i := range value.Attempts {
			a := &value.Attempts[i]
			if a.ID != id {
				continue
			}
			if a.Status != "running" {
				if a.Status == status && string(a.Output) == string(output) && a.Error == detail {
					return id, errJournalUnchanged
				}
				return "", ErrRunConflict
			}
			if a.Generation != fence.ExecutionGeneration {
				return "", ErrStaleWriter
			}
			a.Status = status
			a.Output = append(json.RawMessage(nil), output...)
			a.Error = detail
			a.FinishedAt = time.Now().UTC()
			return id, nil
		}
		return "", ErrRunConflict
	})
}

func (s *Store) CheckpointRun(ctx context.Context, fence run.Fence, status, eventType string, project ProjectRun) (run.Run, error) {
	return s.mutateRun(ctx, fence, eventType, project, func(value *run.Run) (string, error) { value.Status = status; return "", nil })
}

func (s *Store) InterruptRun(ctx context.Context, fence run.Fence, project ProjectRun) (run.Run, error) {
	return s.mutateRun(ctx, fence, "run.interrupted", project, func(value *run.Run) (string, error) {
		value.Status = "failed"
		for i := range value.Attempts {
			if value.Attempts[i].Status == "running" {
				value.Attempts[i].Status = "unknown"
			}
		}
		return "", nil
	})
}

// AdvanceRun 以commandId仲裁恢复：只有成功节点或未调用节点可自动继续，未知副作用拒绝。
// allowInterrupted只供已有显式确认的Workflow恢复策略使用，Agents必须传false。
func (s *Store) AdvanceRun(ctx context.Context, fence run.Fence, nextGeneration uint64, commandID string, allowInterrupted bool, project ProjectRun) (run.Run, run.Fence, error) {
	current, readErr := s.GetRun(ctx, fence.RunID)
	if readErr != nil {
		return run.Run{}, run.Fence{}, readErr
	}
	if applied, ok := current.Commands[commandID]; ok && applied == nextGeneration && nextGeneration == fence.ExecutionGeneration+1 && current.WriterEpoch == fence.WriterEpoch && current.RuntimeGeneration == fence.RuntimeGeneration {
		return current, current.Fence, nil
	}

	value, err := s.mutateRun(ctx, fence, "run.recovered", project, func(value *run.Run) (string, error) {
		if commandID == "" || nextGeneration != value.ExecutionGeneration+1 {
			return "", ErrRunConflict
		}
		if _, ok := value.Commands[commandID]; ok {
			return "", ErrRunConflict
		}
		if !allowInterrupted && !run.RecoveryFor(*value).CanResume {
			return "", ErrUnsafeRecovery
		}
		value.ExecutionGeneration = nextGeneration
		value.Status = "running"
		if value.Commands == nil {
			value.Commands = map[string]uint64{}
		}
		value.Commands[commandID] = nextGeneration
		return "", nil
	})
	return value, value.Fence, err
}

func AttemptID(runID, nodeID string, number int) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d", runID, nodeID, number)))
	return "attempt-" + hex.EncodeToString(sum[:16])
}

func (s *Store) JournalEvents(ctx context.Context, id string, after uint64) ([]run.Event, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT event_json FROM run_journal_events WHERE run_id=? AND sequence>? ORDER BY sequence", id, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []run.Event
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		var event run.Event
		if err = json.Unmarshal(raw, &event); err != nil {
			return nil, err
		}
		result = append(result, event)
	}
	return result, rows.Err()
}
