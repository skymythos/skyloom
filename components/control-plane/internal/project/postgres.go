package project

import (
	"context"
	_ "embed"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresRepository struct{ pool *pgxpool.Pool }

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	return &PostgresRepository{pool: pool}, nil
}

//go:embed migrations/001_projects.sql
var projectMigration string

func (r *PostgresRepository) Migrate(ctx context.Context) error {
	if r == nil || r.pool == nil {
		return errors.New("PostgreSQL repository is unavailable")
	}
	if _, err := r.pool.Exec(ctx, projectMigration); err != nil {
		return fmt.Errorf("migrate projects: %w", err)
	}
	return nil
}

func (r *PostgresRepository) Create(ctx context.Context, value Project) error {
	_, err := r.pool.Exec(ctx, `INSERT INTO knowledge.projects
(id,workspace_id,name,description,created_by,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7)`, value.ID, value.WorkspaceID, value.Name, value.Description, value.CreatedBy, value.CreatedAt, value.UpdatedAt)
	var postgresError *pgconn.PgError
	if errors.As(err, &postgresError) && postgresError.Code == "23505" {
		return ErrConflict
	}
	if errors.As(err, &postgresError) && postgresError.Code == "23503" {
		return ErrInvalid
	}
	if err != nil {
		return fmt.Errorf("create project: %w", err)
	}
	return nil
}

func (r *PostgresRepository) Get(ctx context.Context, id string) (Project, error) {
	var value Project
	err := r.pool.QueryRow(ctx, `SELECT id,workspace_id,name,description,created_by,created_at,updated_at FROM knowledge.projects WHERE id=$1`, id).Scan(&value.ID, &value.WorkspaceID, &value.Name, &value.Description, &value.CreatedBy, &value.CreatedAt, &value.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Project{}, ErrNotFound
	}
	if err != nil {
		return Project{}, fmt.Errorf("read project: %w", err)
	}
	return value, nil
}

func (r *PostgresRepository) List(ctx context.Context, workspaceID string) ([]Project, error) {
	rows, err := r.pool.Query(ctx, `SELECT id,workspace_id,name,description,created_by,created_at,updated_at FROM knowledge.projects WHERE workspace_id=$1 ORDER BY name,id`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	defer rows.Close()
	values := make([]Project, 0)
	for rows.Next() {
		var value Project
		if err = rows.Scan(&value.ID, &value.WorkspaceID, &value.Name, &value.Description, &value.CreatedBy, &value.CreatedAt, &value.UpdatedAt); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate projects: %w", err)
	}
	return values, nil
}
