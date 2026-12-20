package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (s *Store) initProjectDispatch(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS project_dispatch_authorities(workspace TEXT NOT NULL, project TEXT NOT NULL, parent TEXT NOT NULL, document BLOB NOT NULL, PRIMARY KEY(workspace,project,parent));
 CREATE TABLE IF NOT EXISTS project_dispatch_records(id TEXT PRIMARY KEY, workspace TEXT NOT NULL, project TEXT NOT NULL, parent TEXT NOT NULL, work TEXT NOT NULL, operation_revision INTEGER NOT NULL, document BLOB NOT NULL, UNIQUE(workspace,project,parent,work,operation_revision));
 CREATE INDEX IF NOT EXISTS project_dispatch_scope ON project_dispatch_records(workspace,project,parent,work,operation_revision);
 DROP TRIGGER IF EXISTS project_dispatch_created;
 CREATE TRIGGER project_dispatch_created AFTER INSERT ON project_dispatch_records BEGIN
  INSERT INTO project_source_state(project,last_sequence) VALUES(NEW.project,0) ON CONFLICT DO NOTHING;
  UPDATE project_source_state SET last_sequence=last_sequence+1 WHERE project=NEW.project;
  INSERT INTO project_source_events(project,sequence,document) SELECT NEW.project,last_sequence,json_object('schemaVersion',1,'workspaceId',NEW.workspace,'projectId',NEW.project,'parentConversationId',NEW.parent,'sequence',last_sequence,'eventId','dispatch:'||NEW.id||':revision:'||json_extract(NEW.document,'$.operation.revision'),'type','dispatch.'||json_extract(NEW.document,'$.operation.phase'),'dispatchId',NEW.id,'dispatchRevision',json_extract(NEW.document,'$.operation.revision'),'threadId',json_extract(NEW.document,'$.operation.threadId'),'workItemId',NEW.work,'occurredAt',json_extract(NEW.document,'$.operation.createdAt'),'causationId','dispatch:'||NEW.id||':revision:'||json_extract(NEW.document,'$.operation.revision')) FROM project_source_state WHERE project=NEW.project;
  DELETE FROM project_source_events WHERE project=NEW.project AND sequence<=(SELECT max(0,last_sequence-1024) FROM project_source_state WHERE project=NEW.project);
 END;
 DROP TRIGGER IF EXISTS project_dispatch_changed;
 CREATE TRIGGER project_dispatch_changed AFTER UPDATE ON project_dispatch_records WHEN json_extract(NEW.document,'$.operation.revision')<>json_extract(OLD.document,'$.operation.revision') BEGIN
  INSERT INTO project_source_state(project,last_sequence) VALUES(NEW.project,0) ON CONFLICT DO NOTHING;
  UPDATE project_source_state SET last_sequence=last_sequence+1 WHERE project=NEW.project;
  INSERT INTO project_source_events(project,sequence,document) SELECT NEW.project,last_sequence,json_object('schemaVersion',1,'workspaceId',NEW.workspace,'projectId',NEW.project,'parentConversationId',NEW.parent,'sequence',last_sequence,'eventId','dispatch:'||NEW.id||':revision:'||json_extract(NEW.document,'$.operation.revision'),'type','dispatch.'||json_extract(NEW.document,'$.operation.phase'),'dispatchId',NEW.id,'dispatchRevision',json_extract(NEW.document,'$.operation.revision'),'threadId',json_extract(NEW.document,'$.operation.threadId'),'workItemId',NEW.work,'turnId',json_extract(NEW.document,'$.operation.turnId'),'executionGeneration',COALESCE(json_extract(NEW.document,'$.operation.executionGeneration'),0),'occurredAt',CASE WHEN json_extract(NEW.document,'$.operation.phase')='accepted' THEN COALESCE(json_extract(NEW.document,'$.acceptedAt'),json_extract(NEW.document,'$.operation.updatedAt')) ELSE json_extract(NEW.document,'$.operation.updatedAt') END,'causationId','dispatch:'||NEW.id||':revision:'||json_extract(NEW.document,'$.operation.revision')) FROM project_source_state WHERE project=NEW.project;
  DELETE FROM project_source_events WHERE project=NEW.project AND sequence<=(SELECT max(0,last_sequence-1024) FROM project_source_state WHERE project=NEW.project);
 END;`)
	return err
}

// ProjectDispatch 仅处理已由 Runner 身份或控制面 RPC 限定作用域的命令。
func (s *Store) ProjectDispatch(ctx context.Context, q api.Request) (any, error) {
	var command api.ProjectDispatchCommand
	if json.Unmarshal(q.Value, &command) != nil || q.WorkspaceID == "" || command.Authority.WorkspaceID != q.WorkspaceID {
		return nil, ErrInvalid
	}
	switch q.Operation {
	case api.DispatchActivate:
		return s.activateDispatch(ctx, command.Authority)
	case api.DispatchCreate:
		return s.createDispatch(ctx, command)
	case api.DispatchGet:
		return s.getDispatch(ctx, command)
	case api.DispatchList:
		return s.listDispatch(ctx, command.Authority)
	default:
		return s.projectDispatchControl(ctx, q.Operation, command)
	}
}

func (s *Store) projectDispatchControl(ctx context.Context, operation string, command api.ProjectDispatchCommand) (any, error) {
	switch operation {
	case api.DispatchClaim:
		return s.claimDispatchPreparation(ctx, command.Authority)
	case api.DispatchPrepared:
		return s.completeDispatchPreparation(ctx, command)
	case api.DispatchDecide, api.DispatchCancel, api.DispatchStopSource:
		return s.mutateDispatch(ctx, operation, command)
	case api.DispatchSources:
		return s.dispatchSources(ctx, command.Authority)
	default:
		return nil, ErrInvalid
	}
}

func (s *Store) activateDispatch(ctx context.Context, authority api.ProjectDispatchAuthority) (any, error) {
	if !validDispatchAuthority(authority, s.owner) {
		return nil, ErrForbidden
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err = s.authorizeDispatchAuthority(ctx, tx, authority); err != nil {
		return nil, err
	}
	var prior []byte
	err = tx.QueryRowContext(ctx, `SELECT document FROM project_dispatch_authorities WHERE workspace=? AND project=? AND parent=?`, authority.WorkspaceID, authority.ProjectID, authority.ParentConversationID).Scan(&prior)
	if err == nil {
		var existing api.ProjectDispatchAuthority
		if json.Unmarshal(prior, &existing) != nil || existing != authority {
			return nil, ErrConflict
		}
		return existing, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO project_dispatch_authorities(workspace,project,parent,document) VALUES(?,?,?,?)`, authority.WorkspaceID, authority.ProjectID, authority.ParentConversationID, encode(authority)); err != nil {
		return nil, err
	}
	return authority, tx.Commit()
}

func validDispatchAuthority(a api.ProjectDispatchAuthority, owner string) bool {
	return a.UserID == owner && validID(a.WorkspaceID) && validID(a.ProjectID) && validID(a.ParentConversationID) && a.OrganizationID != "" && a.Epoch != 0
}
func (s *Store) authorizeDispatchAuthority(ctx context.Context, tx *sql.Tx, a api.ProjectDispatchAuthority) error {
	parent, err := s.conversation(ctx, tx, a.WorkspaceID, a.ParentConversationID)
	if err != nil {
		return err
	}
	project, err := s.project(ctx, tx, a.WorkspaceID, a.ProjectID, true)
	if err != nil {
		return err
	}
	if parent.UserID != s.owner || parent.ProjectID != project.ID || !projectMainSession(localProjectScope{parent, project}) {
		return ErrForbidden
	}
	return nil
}

func dispatchAuthority(ctx context.Context, q queryer, a api.ProjectDispatchAuthority) error {
	var raw []byte
	if err := q.QueryRowContext(ctx, `SELECT document FROM project_dispatch_authorities WHERE workspace=? AND project=? AND parent=?`, a.WorkspaceID, a.ProjectID, a.ParentConversationID).Scan(&raw); err != nil {
		return err
	}
	var existing api.ProjectDispatchAuthority
	if json.Unmarshal(raw, &existing) != nil || existing != a {
		return ErrForbidden
	}
	return nil
}

func dispatchRecord(ctx context.Context, q queryer, a api.ProjectDispatchAuthority, work string, revision uint64) (api.ProjectDispatchRecord, error) {
	var value api.ProjectDispatchRecord
	var raw []byte
	statement := `SELECT document FROM project_dispatch_records WHERE workspace=? AND project=? AND parent=? AND work=?`
	args := []any{a.WorkspaceID, a.ProjectID, a.ParentConversationID, work}
	if revision != 0 {
		statement += ` AND operation_revision=?`
		args = append(args, revision)
	} else {
		statement += ` ORDER BY operation_revision DESC LIMIT 1`
	}
	err := q.QueryRowContext(ctx, statement, args...).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return value, ErrNotFound
	}
	if err != nil {
		return value, err
	}
	if json.Unmarshal(raw, &value) != nil {
		return value, ErrInvalid
	}
	return value, nil
}
func (s *Store) getDispatch(ctx context.Context, c api.ProjectDispatchCommand) (any, error) {
	if err := dispatchAuthority(ctx, s.db, c.Authority); err != nil {
		return nil, err
	}
	return dispatchRecord(ctx, s.db, c.Authority, c.WorkItemID, c.OperationRevision)
}
func (s *Store) listDispatch(ctx context.Context, a api.ProjectDispatchAuthority) (any, error) {
	if err := dispatchAuthority(ctx, s.db, a); err != nil {
		return nil, err
	}
	return dispatchRecords(ctx, s.db, a)
}
func dispatchRecords(ctx context.Context, q queryer, a api.ProjectDispatchAuthority) ([]api.ProjectDispatchRecord, error) {
	rows, err := q.QueryContext(ctx, `SELECT document FROM project_dispatch_records WHERE workspace=? AND project=? AND parent=? ORDER BY operation_revision,id`, a.WorkspaceID, a.ProjectID, a.ParentConversationID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	values := []api.ProjectDispatchRecord{}
	for rows.Next() {
		var raw []byte
		var v api.ProjectDispatchRecord
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if json.Unmarshal(raw, &v) != nil {
			return nil, ErrInvalid
		}
		values = append(values, v)
	}
	return values, rows.Err()
}
func saveProjectDispatch(ctx context.Context, tx *sql.Tx, v api.ProjectDispatchRecord) error {
	var oldRevision uint64
	if err := tx.QueryRowContext(ctx, `SELECT json_extract(document,'$.operation.revision') FROM project_dispatch_records WHERE id=?`, v.Operation.ID).Scan(&oldRevision); err != nil {
		return err
	}
	if oldRevision != v.Operation.Revision {
		v.Operation.UpdatedAt = time.Now().UTC()
	}
	_, err := tx.ExecContext(ctx, `UPDATE project_dispatch_records SET document=? WHERE id=?`, encode(v), v.Operation.ID)
	return err
}
