package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (s *Store) Clone(ctx context.Context, q api.Request) (any, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if strings.HasPrefix(q.Operation, "clone.legacy.") {
		return s.legacyClones(ctx, tx, q)
	}
	if err = s.prepareCloneOperation(ctx, tx, q); err != nil {
		return nil, err
	}
	switch q.Operation {
	case "clone.list":
		return listClones(ctx, tx, q)
	case "clone.claim", "clone.reconcile":
		return s.claimCloneScope(ctx, tx, q)
	case "clone.create":
		return s.createClone(ctx, tx, q)
	case "clone.complete":
		return s.completeClone(ctx, tx, q)
	default:
		return nil, ErrInvalid
	}
}

func (s *Store) prepareCloneOperation(ctx context.Context, tx *sql.Tx, q api.Request) error {
	if err := s.validateCloneScope(ctx, tx, q); err != nil {
		return err
	}
	if err := interruptExpiredClones(ctx, tx); err != nil {
		return err
	}
	if err := settleArchivedProjectClones(ctx, tx); err != nil {
		return err
	}
	return cloneMigrationAdmission(ctx, tx, q.Operation)
}

func interruptExpiredClones(ctx context.Context, tx *sql.Tx) error {
	// 期限届满才确认执行丢失；重开 Store 不重放结果未知的 running。
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, statement := range []string{
		`UPDATE collaboration SET document=json_set(document,'$.state','interrupted','$.errorCode','chat.repository_clone_interrupted','$.updatedAt',?) WHERE kind='clone' AND json_extract(document,'$.state')='running' AND julianday(json_extract(document,'$.LeaseUntil'))<julianday(?) AND NOT EXISTS(SELECT 1 FROM conversations c JOIN project_purges p ON p.project=json_extract(c.document,'$.projectId') WHERE c.id=collaboration.conversation)`,
		`UPDATE legacy_project_repository_clones SET document=json_set(document,'$.state','interrupted','$.errorCode','chat.repository_clone_interrupted','$.updatedAt',?) WHERE json_extract(document,'$.state')='running' AND julianday(json_extract(document,'$.LeaseUntil'))<julianday(?) AND NOT EXISTS(SELECT 1 FROM project_purges p WHERE p.project=legacy_project_repository_clones.project)`,
		`UPDATE project_repository_clones SET document=json_set(document,'$.state','interrupted','$.errorCode','chat.repository_clone_interrupted','$.updatedAt',?) WHERE json_extract(document,'$.state')='running' AND julianday(json_extract(document,'$.LeaseUntil'))<julianday(?) AND NOT EXISTS(SELECT 1 FROM project_purges p WHERE p.project=project_repository_clones.project)`,
	} {
		if _, err := tx.ExecContext(ctx, statement, now, now); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) createClone(ctx context.Context, tx *sql.Tx, q api.Request) (any, error) {
	d, fields, err := s.cloneInput(q)
	if err != nil {
		return nil, err
	}
	var prior []byte
	err = tx.QueryRowContext(ctx, `SELECT document FROM repository_clone_queue WHERE workspace=? AND conversation=? AND project=? AND json_extract(document,'$.RequestID')=?`, q.WorkspaceID, q.ConversationID, q.ProjectID, d.RequestID).Scan(&prior)
	if err == nil {
		var p struct{ RequestSHA256 string }
		_ = json.Unmarshal(prior, &p)
		if p.RequestSHA256 != d.RequestSHA256 {
			return nil, ErrConflict
		}
		return map[string]any{"record": json.RawMessage(prior), "fresh": false}, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if err = checkCloneDestination(ctx, tx, d); err != nil {
		return nil, err
	}
	running, err := cloneCapacity(ctx, tx, q.Limit)
	if err != nil {
		return nil, err
	}
	state := "queued"
	if running < 2 {
		state = "running"
		expiry, budgetErr := cloneLeaseExpiry(fields)
		if budgetErr != nil {
			return nil, budgetErr
		}
		fields["LeaseUntil"] = encode(expiry)
	}
	fields["state"] = encode(state)
	fields["revision"] = encode(1)
	if err = s.writeClone(ctx, tx, fields, nil); err != nil {
		return nil, err
	}
	return map[string]any{"record": fields, "fresh": state == "running"}, tx.Commit()
}

// checkCloneDestination 在同一创建事务内保持旧项目队列的活动目标唯一合同。
func checkCloneDestination(ctx context.Context, tx *sql.Tx, d cloneInput) error {
	if d.ProjectID == "" {
		return nil
	}
	var active bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM repository_clone_queue WHERE workspace=? AND project=? AND json_extract(document,'$.UserID')=? AND coalesce(json_extract(document,'$.MachineID'),'')=? AND json_extract(document,'$.DestinationKey')=? AND json_extract(document,'$.state') IN ('queued','running'))`, d.WorkspaceID, d.ProjectID, d.UserID, d.MachineID, d.DestinationKey).Scan(&active)
	if err == nil && active {
		return ErrConflict
	}
	return err
}

func cloneCapacity(ctx context.Context, tx *sql.Tx, limit int) (int, error) {
	if limit == 0 {
		limit = 2
	}
	if limit < 2 || limit > 20 {
		return 0, ErrInvalid
	}
	var running, active int
	err := tx.QueryRowContext(ctx, `SELECT coalesce(sum(json_extract(m.document,'$.state')='running'),0),count(*) FROM repository_clone_queue m LEFT JOIN conversations c ON c.id=m.conversation LEFT JOIN project_purges p ON p.project=CASE WHEN m.project<>'' THEN m.project ELSE json_extract(c.document,'$.projectId') END WHERE p.project IS NULL AND json_extract(m.document,'$.state') IN ('queued','running')`).Scan(&running, &active)
	if err == nil && active >= limit {
		return 0, ErrActive
	}
	return running, err
}

func (s *Store) completeClone(ctx context.Context, tx *sql.Tx, q api.Request) (any, error) {
	if (q.Status != "succeeded" && q.Status != "failed") || !safeCloneErrorCode(q.Title) {
		return nil, ErrInvalid
	}
	b, err := readClone(ctx, tx, q)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	var d struct {
		State         string
		Revision      uint64
		LegacyRunning bool
	}
	if json.Unmarshal(b, &fields) != nil || json.Unmarshal(b, &d) != nil {
		return nil, ErrInvalid
	}
	if d.State != "running" || d.LegacyRunning {
		return nil, ErrConflict
	}
	fields["state"] = encode(q.Status)
	fields["path"] = encode(q.Text)
	fields["errorCode"] = encode(q.Title)
	fields["updatedAt"] = encode(time.Now().UTC())
	fields["revision"] = encode(d.Revision + 1)
	if err = s.writeClone(ctx, tx, fields, &d.Revision); err != nil {
		return nil, err
	}
	return fields, tx.Commit()
}

// claimQueuedClone 统一调度会话及项目克隆，始终保持用户同时克隆数不超过 2。
func (s *Store) claimQueuedClone(ctx context.Context, tx *sql.Tx, workspace string) (any, error) {
	empty := map[string]any{"fresh": false}
	var running int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM repository_clone_queue m LEFT JOIN conversations c ON c.id=m.conversation LEFT JOIN project_purges p ON p.project=CASE WHEN m.project<>'' THEN m.project ELSE json_extract(c.document,'$.projectId') END WHERE p.project IS NULL AND json_extract(m.document,'$.state')='running'`).Scan(&running); err != nil {
		return nil, err
	}
	if running >= 2 {
		return empty, tx.Commit()
	}
	var body []byte
	err := tx.QueryRowContext(ctx, `SELECT m.document FROM repository_clone_queue m LEFT JOIN conversations c ON c.id=m.conversation LEFT JOIN projects p ON p.id=CASE WHEN m.project<>'' THEN m.project ELSE json_extract(c.document,'$.projectId') END WHERE json_extract(m.document,'$.state')='queued' AND m.workspace=? AND (m.project='' OR p.id IS NOT NULL) AND (m.project<>'' OR c.deleted=0) AND (p.id IS NULL OR (p.archived=0 AND coalesce(json_extract(p.document,'$.purgeState'),'')='' AND NOT EXISTS(SELECT 1 FROM project_purges WHERE project=p.id))) ORDER BY json_extract(m.document,'$.createdAt'),m.id LIMIT 1`, workspace).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return empty, tx.Commit()
	}
	if err != nil {
		return nil, err
	}
	if err = s.validateQueuedClone(ctx, tx, workspace, body); err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil {
		return nil, ErrInvalid
	}
	var revision uint64
	if json.Unmarshal(fields["revision"], &revision) != nil {
		return nil, ErrInvalid
	}
	fields["state"] = encode("running")
	expiry, err := cloneLeaseExpiry(fields)
	if err != nil {
		return nil, err
	}
	fields["LeaseUntil"] = encode(expiry)
	fields["updatedAt"] = encode(time.Now().UTC())
	fields["revision"] = encode(revision + 1)
	if err = s.writeClone(ctx, tx, fields, &revision); err != nil {
		return nil, err
	}
	return map[string]any{"record": fields, "fresh": true}, tx.Commit()
}
