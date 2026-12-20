package skillworkspace

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_skill_workspace.sql
var migration string

//go:embed migrations/002_retire_personal_scope.sql
var scopeMigration string

type pgQuerier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

type PostgresRepository struct {
	pool  *pgxpool.Pool
	query pgQuerier
}

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool, query: pool}
}

func (r *PostgresRepository) Migrate(ctx context.Context) error {
	_, err := r.query.Exec(ctx, migration+"\n"+scopeMigration)
	return err
}

func (r *PostgresRepository) List(ctx context.Context, workspaceID string) ([]Draft, error) {
	rows, err := r.query.Query(ctx, "SELECT draft,revision FROM skill_workspace_drafts WHERE scope = 'public' OR scope = 'workspace_private' AND workspace_id=$1 ORDER BY id", workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := make([]Draft, 0)
	for rows.Next() {
		var raw []byte
		var revision uint64
		if err = rows.Scan(&raw, &revision); err != nil {
			return nil, err
		}
		var value Draft
		if err = json.Unmarshal(raw, &value); err != nil {
			return nil, err
		}
		value.Revision = revision
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) Load(ctx context.Context, id string) (Draft, error) {
	var raw []byte
	var revision uint64
	err := r.query.QueryRow(ctx, "SELECT draft,revision FROM skill_workspace_drafts WHERE id=$1", id).Scan(&raw, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return Draft{}, ErrNotFound
	}
	if err != nil {
		return Draft{}, err
	}
	var value Draft
	if err := json.Unmarshal(raw, &value); err != nil {
		return Draft{}, err
	}
	value.Revision = revision
	return value, nil
}

func (r *PostgresRepository) Store(ctx context.Context, value Draft, expected uint64) (Draft, error) {
	if !activeDraftIdentity(value) {
		return Draft{}, ErrInvalid
	}
	value.Revision = expected + 1
	raw, err := json.Marshal(value)
	if err != nil {
		return Draft{}, err
	}
	var saved []byte
	var revision uint64
	if expected == 0 {
		err = r.query.QueryRow(ctx, `INSERT INTO skill_workspace_drafts(id,scope,workspace_id,name,draft,revision,updated_at)
VALUES($1,$2,NULLIF($3,''),$4,$5,1,$6) ON CONFLICT DO NOTHING RETURNING draft,revision`, value.ID, value.Scope, value.WorkspaceID, value.Name, raw, value.UpdatedAt).Scan(&saved, &revision)
	} else {
		err = r.query.QueryRow(ctx, `UPDATE skill_workspace_drafts SET draft=$2,revision=revision+1,updated_at=$3,scope=$5,workspace_id=NULLIF($6,'')
WHERE id=$1 AND revision=$4 RETURNING draft,revision`, value.ID, raw, value.UpdatedAt, expected, value.Scope, value.WorkspaceID).Scan(&saved, &revision)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return Draft{}, ErrRevisionConflict
	}
	if err != nil {
		return Draft{}, err
	}
	if err := json.Unmarshal(saved, &value); err != nil {
		return Draft{}, err
	}
	value.Revision = revision
	return value, nil
}

func (r *PostgresRepository) Delete(ctx context.Context, id string, expected uint64) error {
	tag, err := r.query.Exec(ctx, "DELETE FROM skill_workspace_drafts WHERE id=$1 AND revision=$2", id, expected)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	if _, loadErr := r.Load(ctx, id); errors.Is(loadErr, ErrNotFound) {
		return ErrNotFound
	} else if loadErr != nil {
		return loadErr
	}
	return ErrRevisionConflict
}
