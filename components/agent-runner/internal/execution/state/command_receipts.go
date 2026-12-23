package state

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
)

// CommandRecord 随已验证的Runtime archive保存幂等回执，不包含执行凭据。
type CommandRecord struct {
	Scope             string `json:"scope"`
	Key               string `json:"key"`
	Fingerprint       string `json:"fingerprint"`
	Status            string `json:"status"`
	ResponseJSON      []byte `json:"responseJson,omitempty"`
	AppliedSnapshot   []byte `json:"appliedSnapshot"`
	AppliedGeneration uint64 `json:"appliedGeneration"`
}

// ExportCommandReceipts 只导出已原子应用到此Task的命令；没有应用证据的processing不推断成功。
func (s *Store) ExportCommandReceipts(ctx context.Context, taskID string) ([]CommandRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT i.scope,i.idempotency_key,i.fingerprint,i.status,i.response_json,r.snapshot_json,r.generation FROM command_inbox i JOIN command_receipts r ON i.scope=r.scope AND i.idempotency_key=r.idempotency_key AND i.fingerprint=r.fingerprint WHERE json_extract(r.snapshot_json,'$.taskId')=? ORDER BY i.scope,i.idempotency_key`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []CommandRecord
	for rows.Next() {
		var record CommandRecord
		if err = rows.Scan(&record.Scope, &record.Key, &record.Fingerprint, &record.Status, &record.ResponseJSON, &record.AppliedSnapshot, &record.AppliedGeneration); err != nil {
			return nil, err
		}
		result = append(result, record)
	}
	return result, rows.Err()
}

func importCommandReceipts(ctx context.Context, tx *sql.Tx, records []CommandRecord, taskID string) error {
	for _, record := range records {
		var snapshot dagrun.Snapshot
		if record.Scope == "" || record.Key == "" || record.Fingerprint == "" || (record.Status != "processing" && record.Status != "completed") || record.AppliedGeneration == 0 || json.Unmarshal(record.AppliedSnapshot, &snapshot) != nil || snapshot.TaskID == "" || (taskID != "" && snapshot.TaskID != taskID) || uint64(max(snapshot.ExecutionGeneration, 1)) != record.AppliedGeneration {
			return ErrRunConflict
		}
		var fingerprint, status string
		var storedResponse []byte
		err := tx.QueryRowContext(ctx, "SELECT fingerprint,status,response_json FROM command_inbox WHERE scope=? AND idempotency_key=?", record.Scope, record.Key).Scan(&fingerprint, &status, &storedResponse)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		exists := err == nil
		if exists && (fingerprint != record.Fingerprint || (status == "completed" && record.Status == "completed" && !bytes.Equal(storedResponse, record.ResponseJSON))) {
			return ErrRunConflict
		}
		var applied []byte
		var generation uint64
		err = tx.QueryRowContext(ctx, "SELECT fingerprint,snapshot_json,generation FROM command_receipts WHERE scope=? AND idempotency_key=?", record.Scope, record.Key).Scan(&fingerprint, &applied, &generation)
		if err == nil {
			if fingerprint != record.Fingerprint || generation != record.AppliedGeneration || !bytes.Equal(applied, record.AppliedSnapshot) {
				return ErrRunConflict
			}
		} else if errors.Is(err, sql.ErrNoRows) {
			if _, err = tx.ExecContext(ctx, `INSERT INTO command_receipts(scope,idempotency_key,fingerprint,snapshot_json,generation) VALUES(?,?,?,?,?)`, record.Scope, record.Key, record.Fingerprint, record.AppliedSnapshot, record.AppliedGeneration); err != nil {
				return err
			}
		} else {
			return err
		}
		response := record.ResponseJSON
		if response == nil {
			response = []byte{}
		}
		// 已完成回执不能被旧archive降级；本地processing可由已验证的完成证据补齐。
		if !exists {
			_, err = tx.ExecContext(ctx, `INSERT INTO command_inbox(scope,idempotency_key,fingerprint,status,response_json,updated_at) VALUES(?,?,?,?,?,datetime('now'))`, record.Scope, record.Key, record.Fingerprint, record.Status, response)
		} else if status == "processing" && record.Status == "completed" {
			_, err = tx.ExecContext(ctx, `UPDATE command_inbox SET status=?,response_json=?,updated_at=datetime('now') WHERE scope=? AND idempotency_key=?`, record.Status, response, record.Scope, record.Key)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
func (s *Store) ImportCommandReceipts(ctx context.Context, records []CommandRecord) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = importCommandReceipts(ctx, tx, records, ""); err != nil {
		return err
	}
	return tx.Commit()
}
