package connectordefinition

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresRepository struct {
	pool *pgxpool.Pool
}

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, ErrInvalid
	}
	return &PostgresRepository{pool: pool}, nil
}
func scanConnectorDefinition(row pgx.Row) (ConnectorDefinition, error) {
	var value ConnectorDefinition
	err := row.Scan(&value.ID, &value.WorkspaceID, &value.Name, &value.Category, &value.Description, &value.EnvironmentName, &value.AuthorizationURL, &value.Custom, &value.Exposed, &value.Revision, &value.UpdatedBy, &value.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ConnectorDefinition{}, ErrNotFound
	}
	return value, err
}
func (r *PostgresRepository) ListConnectorDefinitions(ctx context.Context, workspaceID string, includeHidden bool) ([]ConnectorDefinition, error) {
	rows, err := r.pool.Query(ctx, `SELECT id,workspace_id,name,category,description,environment_name,authorization_url,custom,exposed,revision,updated_by::text,updated_at FROM workspace_connector_definitions WHERE workspace_id=$1 AND ($2 OR exposed=true) ORDER BY custom,name`, workspaceID, includeHidden)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []ConnectorDefinition{}
	for rows.Next() {
		var value ConnectorDefinition
		if err = rows.Scan(&value.ID, &value.WorkspaceID, &value.Name, &value.Category, &value.Description, &value.EnvironmentName, &value.AuthorizationURL, &value.Custom, &value.Exposed, &value.Revision, &value.UpdatedBy, &value.UpdatedAt); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

// SaveConnectorDefinition 将目录定义 CAS 与审计原子提交，避免存在未审计的配置。
func (r *PostgresRepository) SaveConnectorDefinition(ctx context.Context, value ConnectorDefinition, expected uint64) (ConnectorDefinition, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return ConnectorDefinition{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if expected == 0 {
		value.Revision = 1
		_, err = tx.Exec(ctx, `INSERT INTO workspace_connector_definitions(workspace_id,id,name,category,description,environment_name,authorization_url,custom,exposed,revision,updated_by,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,1,$10,$11)`, value.WorkspaceID, value.ID, value.Name, value.Category, value.Description, value.EnvironmentName, value.AuthorizationURL, value.Custom, value.Exposed, value.UpdatedBy, value.UpdatedAt)
		if err != nil {
			return ConnectorDefinition{}, ErrConflict
		}
	} else {
		value, err = scanConnectorDefinition(tx.QueryRow(ctx, `UPDATE workspace_connector_definitions SET name=$3,category=$4,description=$5,environment_name=$6,authorization_url=$7,custom=$8,exposed=$9,revision=revision+1,updated_by=$10,updated_at=$11 WHERE workspace_id=$1 AND id=$2 AND revision=$12 RETURNING id,workspace_id,name,category,description,environment_name,authorization_url,custom,exposed,revision,updated_by::text,updated_at`, value.WorkspaceID, value.ID, value.Name, value.Category, value.Description, value.EnvironmentName, value.AuthorizationURL, value.Custom, value.Exposed, value.UpdatedBy, value.UpdatedAt, expected))
		if errors.Is(err, ErrNotFound) {
			return ConnectorDefinition{}, ErrConflict
		}
		if err != nil {
			return ConnectorDefinition{}, err
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO workspace_governance_audit(workspace_id,resource_kind,resource_id,action,actor_user_id,revision,occurred_at) VALUES($1,'connector',$2,'save',$3,$4,$5)`, value.WorkspaceID, value.ID, value.UpdatedBy, value.Revision, value.UpdatedAt); err != nil {
		return ConnectorDefinition{}, err
	}
	return value, tx.Commit(ctx)
}

// DeleteConnectorDefinition 只删除匹配 revision 的自定义连接器，审计失败时撤销删除。
func (r *PostgresRepository) DeleteConnectorDefinition(ctx context.Context, workspaceID, connectorID string, expected uint64, actor string, at time.Time) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	command, err := tx.Exec(ctx, `DELETE FROM workspace_connector_definitions WHERE workspace_id=$1 AND id=$2 AND revision=$3 AND custom=true`, workspaceID, connectorID, expected)
	if err != nil || command.RowsAffected() != 1 {
		return ErrConflict
	}
	if _, err = tx.Exec(ctx, `INSERT INTO workspace_governance_audit(workspace_id,resource_kind,resource_id,action,actor_user_id,revision,occurred_at) VALUES($1,'connector',$2,'delete',$3,$4,$5)`, workspaceID, connectorID, actor, expected, at); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

var _ Repository = (*PostgresRepository)(nil)
