package remotetask

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const maxLegacyTaskStateBytes = 4 << 20

type legacyPersistedState struct {
	Version int               `json:"version"`
	Records []persistedRecord `json:"records"`
}

// ImportLegacyFile performs a migration-only, read-only import of the former
// JSON Task state. The import is atomic, can be rerun when every existing row
// is identical, and fails closed instead of overwriting PostgreSQL state.
func (r *PostgresRepository) ImportLegacyFile(ctx context.Context, path string) (int, error) {
	if r == nil || r.pool == nil || !filepath.IsAbs(path) {
		return 0, errors.New("legacy task state import requires a PostgreSQL repository and absolute path")
	}
	file, err := os.Open(filepath.Clean(path))
	if err != nil {
		return 0, fmt.Errorf("open legacy task state: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxLegacyTaskStateBytes {
		return 0, errors.New("legacy task state must be a regular file no larger than 4 MiB")
	}
	decoder := json.NewDecoder(io.LimitReader(file, maxLegacyTaskStateBytes+1))
	decoder.DisallowUnknownFields()
	var state legacyPersistedState
	if err = decoder.Decode(&state); err != nil {
		return 0, fmt.Errorf("decode legacy task state: %w", err)
	}
	var trailing any
	if err = decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return 0, errors.New("legacy task state contains trailing data")
	}
	if state.Version < 1 || state.Version > 3 {
		return 0, errors.New("unsupported legacy task state version")
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin legacy task state import: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	seen := make(map[string]struct{}, len(state.Records))
	imported := 0
	for _, candidate := range state.Records {
		candidate = normalizePersistedRecord(candidate)
		if candidate.TaskID == "" || candidate.WorkspaceID == "" || candidate.SandboxID == "" {
			return 0, errors.New("legacy task state contains an invalid record")
		}
		if _, duplicate := seen[candidate.TaskID]; duplicate {
			return 0, fmt.Errorf("legacy task state repeats task %q", candidate.TaskID)
		}
		seen[candidate.TaskID] = struct{}{}
		payload, marshalErr := taskRecordPayload(candidate)
		if marshalErr != nil {
			return 0, marshalErr
		}
		tag, insertErr := tx.Exec(ctx, `INSERT INTO task_orchestration_records
(task_id,workspace_id,sandbox_id,revision,status,runtime_generation,active_execution_generation,payload)
VALUES ($1,$2,$3,1,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, candidate.TaskID, candidate.WorkspaceID, candidate.SandboxID, recordStatus(candidate), candidate.RuntimeGeneration, candidate.ActiveExecutionGeneration, payload)
		if insertErr != nil {
			return 0, fmt.Errorf("import legacy task %s: %w", candidate.TaskID, insertErr)
		}
		if tag.RowsAffected() == 1 {
			imported++
			continue
		}
		existing, loadErr := scanTaskRecord(tx.QueryRow(ctx, "SELECT "+taskRecordColumns+" FROM task_orchestration_records WHERE task_id=$1", candidate.TaskID))
		if loadErr != nil {
			return 0, fmt.Errorf("verify existing task %s: %w", candidate.TaskID, loadErr)
		}
		existingPayload, marshalErr := taskRecordPayload(existing)
		if marshalErr != nil || !bytes.Equal(existingPayload, payload) {
			return 0, fmt.Errorf("legacy task %s conflicts with PostgreSQL authority", candidate.TaskID)
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit legacy task state import: %w", err)
	}
	return imported, nil
}
