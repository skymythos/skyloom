package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type legacyCloneInput struct {
	cloneInput
	State      string `json:"state"`
	ErrorCode  string `json:"errorCode"`
	LeaseUntil *time.Time
	MigratedAt *time.Time
}

func cloneMigrationAdmission(ctx context.Context, tx *sql.Tx, operation string) error {
	if operation != "clone.create" && operation != "clone.claim" && operation != "clone.reconcile" {
		return nil
	}
	var pending int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM metadata WHERE key='clone_legacy_pending'`).Scan(&pending); err != nil {
		return err
	}
	if pending > 0 {
		return ErrActive
	}
	return nil
}

func (s *Store) legacyClones(ctx context.Context, tx *sql.Tx, q api.Request) (any, error) {
	switch q.Operation {
	case "clone.legacy.status":
		var ready int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM metadata WHERE key='clone_legacy_ready'`).Scan(&ready); err != nil {
			return nil, err
		}
		return map[string]any{"ready": ready > 0}, tx.Commit()
	case "clone.legacy.begin":
		_, err := tx.ExecContext(ctx, `INSERT INTO metadata(key,value) SELECT 'clone_legacy_pending','1' WHERE NOT EXISTS(SELECT 1 FROM metadata WHERE key='clone_legacy_ready') ON CONFLICT DO NOTHING`)
		if err != nil {
			return nil, err
		}
	case "clone.legacy.finish":
		if _, err := tx.ExecContext(ctx, `INSERT INTO metadata(key,value) VALUES('clone_legacy_ready','1') ON CONFLICT DO NOTHING`); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM metadata WHERE key='clone_legacy_pending'`); err != nil {
			return nil, err
		}
	case "clone.legacy.import":
		if err := s.importLegacyClones(ctx, tx, q.Value); err != nil {
			return nil, err
		}
	default:
		return nil, ErrInvalid
	}
	return map[string]any{"accepted": true}, tx.Commit()
}

func (s *Store) importLegacyClones(ctx context.Context, tx *sql.Tx, data []byte) error {
	var records []legacyCloneInput
	if json.Unmarshal(data, &records) != nil || len(records) > 100 {
		return ErrInvalid
	}
	for _, record := range records {
		if err := s.importLegacyClone(ctx, tx, record); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) importLegacyClone(ctx context.Context, tx *sql.Tx, source legacyCloneInput) error {
	q := api.Request{WorkspaceID: source.WorkspaceID, ProjectID: source.ProjectID, Value: encode(source.cloneInput)}
	_, fields, err := s.cloneInput(q)
	if err != nil || !validID(source.ProjectID) || !validID(source.WorkspaceID) {
		return ErrInvalid
	}
	var purged int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM project_purges WHERE project=?`, source.ProjectID).Scan(&purged); err != nil {
		return err
	}
	if purged > 0 {
		return nil
	}
	var prior []byte
	err = tx.QueryRowContext(ctx, `SELECT document FROM repository_clone_queue WHERE (id=? OR (workspace=? AND project=? AND json_extract(document,'$.RequestID')=?))`, source.ID, source.WorkspaceID, source.ProjectID, source.RequestID).Scan(&prior)
	if err == nil {
		return s.refreshLegacyRunning(ctx, tx, source, prior)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err = s.prepareLegacyClone(ctx, tx, &source); err != nil {
		return err
	}
	fields["Legacy"] = encode(true)
	fields["LegacyRunning"] = encode(source.State == "running")
	fields["LeaseUntil"] = encode(source.LeaseUntil)
	fields["state"] = encode(source.State)
	fields["errorCode"] = encode(source.ErrorCode)
	fields["revision"] = encode(1)
	return writeLegacyClone(ctx, tx, fields, nil)
}

func (s *Store) prepareLegacyClone(ctx context.Context, tx *sql.Tx, source *legacyCloneInput) error {
	switch source.State {
	case "queued":
		return s.prepareLegacyQueued(ctx, tx, source)
	case "running":
		// 旧 worker 无续租；原 lease 覆盖固定执行期限及收尾宽限，不能按当前预算重新计时。
		if source.LeaseUntil != nil && source.LeaseUntil.Before(time.Now().UTC()) {
			source.State, source.ErrorCode = "interrupted", "chat.repository_clone_interrupted"
		}
	case "succeeded", "failed", "interrupted":
	default:
		return ErrInvalid
	}
	if !safeCloneErrorCode(source.ErrorCode) {
		return ErrInvalid
	}
	return nil
}

func (s *Store) prepareLegacyQueued(ctx context.Context, tx *sql.Tx, source *legacyCloneInput) error {
	source.ErrorCode = ""
	// 已确认转交却丢失本地副本时，旧 PG queued 不能证明 Git 从未执行。
	if source.MigratedAt != nil {
		source.State, source.ErrorCode = "interrupted", "chat.repository_clone_interrupted"
		return nil
	}
	if _, err := s.project(ctx, tx, source.WorkspaceID, source.ProjectID, false); err != nil {
		if errors.Is(err, ErrConflict) {
			source.State, source.ErrorCode = "interrupted", "chat.repository_clone_interrupted"
			return nil
		}
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		source.State, source.ErrorCode = "failed", "chat.session_files_not_found"
	}
	return nil
}

func (s *Store) refreshLegacyRunning(ctx context.Context, tx *sql.Tx, source legacyCloneInput, prior []byte) error {
	var saved struct {
		ID, RequestSHA256 string
		LegacyRunning     bool
		Revision          uint64
	}
	if json.Unmarshal(prior, &saved) != nil || saved.ID != source.ID || saved.RequestSHA256 != source.RequestSHA256 {
		return ErrConflict
	}
	if !saved.LegacyRunning || source.State == "running" {
		return nil
	}
	if err := s.prepareLegacyClone(ctx, tx, &source); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(prior, &fields)
	fields["LegacyRunning"] = encode(false)
	fields["state"] = encode(source.State)
	fields["errorCode"] = encode(source.ErrorCode)
	fields["updatedAt"] = source.UpdatedAt
	fields["revision"] = encode(saved.Revision + 1)
	return writeLegacyClone(ctx, tx, fields, &saved.Revision)
}

func writeLegacyClone(ctx context.Context, tx *sql.Tx, fields map[string]json.RawMessage, revision *uint64) error {
	var d struct {
		ID, ProjectID, WorkspaceID string
		Revision                   uint64
	}
	if json.Unmarshal(encode(fields), &d) != nil {
		return ErrInvalid
	}
	if revision == nil {
		_, err := tx.ExecContext(ctx, `INSERT INTO legacy_project_repository_clones(id,project,workspace,revision,document) VALUES(?,?,?,?,?)`, d.ID, d.ProjectID, d.WorkspaceID, d.Revision, encode(fields))
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE legacy_project_repository_clones SET revision=?,document=? WHERE id=? AND revision=?`, d.Revision, encode(fields), d.ID, *revision)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return ErrConflict
	}
	return err
}
