package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"strings"
)

func parseProjectPurge(q api.Request) (api.ProjectPurgeRequest, string, error) {
	var input api.ProjectPurgeRequest
	if !validID(q.ProjectID) || !validPurgeKey(q.IdempotencyKey) || q.ExpectedRevision == 0 {
		return input, "", ErrInvalid
	}
	if json.Unmarshal(q.Value, &input) != nil || input.ConfirmName == "" {
		return input, "", ErrInvalid
	}
	fingerprint := digest(struct {
		ID          string
		Revision    uint64
		ConfirmName string
	}{q.ProjectID, q.ExpectedRevision, input.ConfirmName})
	return input, fingerprint, nil
}

func (s *Store) loadPurgeIntent(ctx context.Context, q api.Request, input api.ProjectPurgeRequest, fingerprint string) (ProjectPurgePlan, bool, error) {
	var plan ProjectPurgePlan
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return plan, false, err
	}
	defer func() { _ = tx.Rollback() }()
	var key, savedDigest, state string
	var body []byte
	err = tx.QueryRowContext(ctx, `SELECT key,digest,state,document FROM project_purges WHERE project=? AND workspace=?`, q.ProjectID, q.WorkspaceID).Scan(&key, &savedDigest, &state, &body)
	if errors.Is(err, sql.ErrNoRows) {
		if err = purgeCommandUnused(ctx, tx, q); err != nil {
			return plan, false, rollbackUnstartedPurge(tx, err)
		}
		plan, err = s.createPurgeIntent(ctx, tx, q, input, fingerprint)
		if err != nil {
			return plan, false, rollbackUnstartedPurge(tx, err)
		}
	} else if err == nil {
		plan, err = decodePurgePlan(body, key, savedDigest, q.IdempotencyKey, fingerprint)
	}
	if err != nil {
		return plan, false, err
	}
	if err = tx.Commit(); err != nil {
		return plan, false, err
	}
	return plan, state == "complete", nil
}

func purgeCommandUnused(ctx context.Context, tx *sql.Tx, q api.Request) error {
	var prior int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM project_commands WHERE workspace=? AND key=?`, q.WorkspaceID, q.IdempotencyKey).Scan(&prior); err != nil {
		return err
	}
	if prior > 0 {
		return ErrConflict
	}
	return nil
}

func (s *Store) createPurgeIntent(ctx context.Context, tx *sql.Tx, q api.Request, input api.ProjectPurgeRequest, fingerprint string) (ProjectPurgePlan, error) {
	plan, err := s.preparePurgePlan(ctx, tx, q, input)
	if err != nil {
		return plan, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO project_purges(project,workspace,key,digest,state,document) VALUES(?,?,?,?,?,?)`, q.ProjectID, q.WorkspaceID, q.IdempotencyKey, fingerprint, "purging", encode(plan)); err != nil {
		return plan, err
	}
	plan.Project.PurgeState = "purging"
	plan.Project.PurgeError = ""
	_, err = tx.ExecContext(ctx, `UPDATE projects SET document=? WHERE id=?`, encode(plan.Project), q.ProjectID)
	return plan, err
}

func (s *Store) preparePurgePlan(ctx context.Context, tx *sql.Tx, q api.Request, input api.ProjectPurgeRequest) (ProjectPurgePlan, error) {
	plan := ProjectPurgePlan{Directories: map[string]string{}}
	project, err := s.confirmPurgeProject(ctx, tx, q, input)
	if err != nil {
		return plan, err
	}
	plan.Project = project
	if err = s.requirePurgeCapabilities(); err != nil {
		return plan, err
	}
	if plan.Conversations, err = purgeConversationIDs(ctx, tx, q); err != nil {
		return plan, err
	}
	if plan.Threads, err = purgeThreads(ctx, tx, q); err != nil {
		return plan, err
	}
	if err = s.validatePurgeScope(ctx, tx, plan); err != nil {
		return plan, err
	}
	return plan, nil
}

func (s *Store) requirePurgeCapabilities() error {
	if s.purgeWorkspace == nil {
		return ErrUnavailable
	}
	if _, ok := s.projectMemoryBackend().(projectmemory.Purger); !ok {
		return ErrUnavailable
	}
	return nil
}

func (s *Store) validatePurgeScope(ctx context.Context, tx *sql.Tx, plan ProjectPurgePlan) error {
	if err := s.purgeExclusiveRoot(ctx, tx, plan.Project); err != nil {
		return err
	}
	return s.purgeWorkspace.Prepare(ctx, plan)
}

// prepareProjectPurge 在控制面关闭准入之前检查前置条件，不持久化意图或修改文件。
func (s *Store) prepareProjectPurge(ctx context.Context, q api.Request) (any, error) {
	input, fingerprint, err := parseProjectPurge(q)
	if err != nil {
		return nil, err
	}
	release, err := s.reserveProjectPurge(ctx, q.WorkspaceID, q.ProjectID)
	if err != nil {
		return nil, err
	}
	defer release()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	var savedKey, savedDigest, project string
	err = tx.QueryRowContext(ctx, `SELECT key,digest,project FROM project_purges WHERE project=? OR (workspace=? AND key=?)`, q.ProjectID, q.WorkspaceID, q.IdempotencyKey).Scan(&savedKey, &savedDigest, &project)
	if err == nil {
		if savedKey != q.IdempotencyKey || savedDigest != fingerprint || project != q.ProjectID {
			return nil, ErrConflict
		}
		return map[string]bool{"ready": true}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if err = purgeCommandUnused(ctx, tx, q); err != nil {
		return nil, err
	}
	if _, err = s.preparePurgePlan(ctx, tx, q, input); err != nil {
		return nil, err
	}
	return map[string]bool{"ready": true}, nil
}

func purgeConversationIDs(ctx context.Context, tx *sql.Tx, q api.Request) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM conversations WHERE workspace=? AND json_extract(document,'$.projectId')=? ORDER BY id`, q.WorkspaceID, q.ProjectID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	ids := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func purgeThreads(ctx context.Context, tx *sql.Tx, q api.Request) ([]api.Thread, error) {
	rows, err := tx.QueryContext(ctx, `SELECT document FROM project_threads WHERE workspace=? AND project=? ORDER BY id`, q.WorkspaceID, q.ProjectID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	threads := []api.Thread{}
	for rows.Next() {
		var raw []byte
		var thread api.Thread
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if json.Unmarshal(raw, &thread) != nil {
			return nil, ErrInvalid
		}
		threads = append(threads, thread)
	}
	return threads, rows.Err()
}

func validPurgeKey(key string) bool {
	return key != "" && key != "." && key != ".." && len(key) <= 200 && !strings.ContainsAny(key, "/\\\x00\r\n")
}

// purgeNotStartedError 只在首次意图事务已明确回滚后产生；commit未知或已有意图绝不使用。
type purgeNotStartedError struct{ cause error }

func (e *purgeNotStartedError) Error() string { return e.cause.Error() }
func rollbackUnstartedPurge(tx *sql.Tx, cause error) error {
	if err := tx.Rollback(); err != nil {
		return errors.Join(cause, err)
	}
	return &purgeNotStartedError{cause: cause}
}
func purgeRefusalReason(err error) string {
	switch {
	case errors.Is(err, ErrConflict):
		return "conflict"
	case errors.Is(err, ErrActive):
		return "active"
	case errors.Is(err, ErrInvalid):
		return "invalid"
	case errors.Is(err, ErrUnavailable):
		return "unavailable"
	default:
		return "preflight_failed"
	}
}

func decodePurgePlan(body []byte, key, digest, expectedKey, expectedDigest string) (ProjectPurgePlan, error) {
	var plan ProjectPurgePlan
	if key != expectedKey || digest != expectedDigest {
		return plan, ErrConflict
	}
	if json.Unmarshal(body, &plan) != nil {
		return plan, ErrInvalid
	}
	return plan, nil
}
