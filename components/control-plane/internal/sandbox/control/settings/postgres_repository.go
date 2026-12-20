package sandboxsettings

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_sandbox_runtime_catalog.sql
var migration001 string

//go:embed migrations/002_remove_native_ssh.sql
var migration002 string

type pgQuerier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

type PostgresRepository struct{ query pgQuerier }

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{query: pool}
}
func (repository *PostgresRepository) Migrate(ctx context.Context) error {
	if _, err := repository.query.Exec(ctx, migration001); err != nil {
		return err
	}
	_, err := repository.query.Exec(ctx, migration002)
	return err
}

type rowScanner interface{ Scan(...any) error }

func scanCatalog(row rowScanner) (Catalog, error) {
	var spec CatalogSpec
	var configuration []byte
	var revision uint64
	var updatedBy string
	var updatedAt time.Time
	err := row.Scan(&configuration, &revision, &updatedBy, &updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Catalog{}, ErrNotFound
	}
	if err != nil {
		return Catalog{}, err
	}
	if err := json.Unmarshal(configuration, &spec); err != nil {
		return Catalog{}, err
	}
	return Catalog{Revision: revision, CatalogSpec: spec, UpdatedBy: updatedBy, UpdatedAt: updatedAt, AgentsSectionPresent: agentsSectionPresent(configuration)}, nil
}

func agentsSectionPresent(configuration []byte) bool {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(configuration, &raw); err != nil {
		return false
	}
	_, ok := raw["agents"]
	return ok
}

const catalogColumns = "configuration,revision,updated_by,updated_at"

func (repository *PostgresRepository) Get(ctx context.Context) (Catalog, error) {
	return scanCatalog(repository.query.QueryRow(ctx, "SELECT "+catalogColumns+" FROM sandbox_runtime_catalog WHERE id=1"))
}

func (repository *PostgresRepository) Save(ctx context.Context, value Catalog, expected uint64) (Catalog, error) {
	configuration, err := json.Marshal(value.CatalogSpec)
	if err != nil {
		return Catalog{}, err
	}
	var row pgx.Row
	if expected == 0 {
		row = repository.query.QueryRow(ctx, "INSERT INTO sandbox_runtime_catalog(id,configuration,revision,updated_by,updated_at) VALUES(1,$1,1,$2,$3) ON CONFLICT DO NOTHING RETURNING "+catalogColumns, configuration, value.UpdatedBy, value.UpdatedAt)
	} else {
		row = repository.query.QueryRow(ctx, "UPDATE sandbox_runtime_catalog SET configuration=$1,revision=revision+1,updated_by=$2,updated_at=$3 WHERE id=1 AND revision=$4 RETURNING "+catalogColumns, configuration, value.UpdatedBy, value.UpdatedAt, expected)
	}
	saved, err := scanCatalog(row)
	if errors.Is(err, ErrNotFound) {
		return Catalog{}, ErrRevisionConflict
	}
	return saved, err
}

func scanWorkspaceOverride(row rowScanner) (WorkspaceOverride, error) {
	var workspaceID string
	var configuration []byte
	var overridden bool
	var revision uint64
	var updatedBy string
	var updatedAt time.Time
	err := row.Scan(&workspaceID, &configuration, &overridden, &revision, &updatedBy, &updatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return WorkspaceOverride{}, ErrNotFound
	}
	if err != nil {
		return WorkspaceOverride{}, err
	}
	result := WorkspaceOverride{WorkspaceID: workspaceID, Revision: revision, UpdatedBy: updatedBy, UpdatedAt: updatedAt, Overridden: overridden}
	if overridden {
		if err := json.Unmarshal(configuration, &result.CatalogSpec); err != nil {
			return WorkspaceOverride{}, err
		}
	}
	return result, nil
}

const workspaceOverrideColumns = "workspace_id,configuration,overridden,revision,updated_by,updated_at"

func (repository *PostgresRepository) GetWorkspaceOverride(ctx context.Context, workspaceID string) (WorkspaceOverride, error) {
	return scanWorkspaceOverride(repository.query.QueryRow(ctx, "SELECT "+workspaceOverrideColumns+" FROM sandbox_runtime_workspace_overrides WHERE workspace_id=$1", workspaceID))
}

func (repository *PostgresRepository) SaveWorkspaceOverride(ctx context.Context, workspaceID string, value Catalog, expected uint64) (WorkspaceOverride, error) {
	configuration, err := json.Marshal(WorkspaceCatalogSpec{Workflow: value.Workflow, Serverless: value.Serverless})
	if err != nil {
		return WorkspaceOverride{}, err
	}
	var row pgx.Row
	if expected == 0 {
		row = repository.query.QueryRow(ctx, "INSERT INTO sandbox_runtime_workspace_overrides(workspace_id,configuration,overridden,revision,updated_by,updated_at) VALUES($1,$2,true,1,$3,$4) ON CONFLICT DO NOTHING RETURNING "+workspaceOverrideColumns, workspaceID, configuration, value.UpdatedBy, value.UpdatedAt)
	} else {
		row = repository.query.QueryRow(ctx, "UPDATE sandbox_runtime_workspace_overrides SET configuration=$1,overridden=true,revision=revision+1,updated_by=$2,updated_at=$3 WHERE workspace_id=$4 AND revision=$5 RETURNING "+workspaceOverrideColumns, configuration, value.UpdatedBy, value.UpdatedAt, workspaceID, expected)
	}
	saved, err := scanWorkspaceOverride(row)
	if errors.Is(err, ErrNotFound) {
		return WorkspaceOverride{}, ErrRevisionConflict
	}
	return saved, err
}

func (repository *PostgresRepository) ResetWorkspaceOverride(ctx context.Context, workspaceID, updatedBy string, updatedAt time.Time, expected uint64) (WorkspaceOverride, error) {
	row := repository.query.QueryRow(ctx, "UPDATE sandbox_runtime_workspace_overrides SET configuration=NULL,overridden=false,revision=revision+1,updated_by=$1,updated_at=$2 WHERE workspace_id=$3 AND overridden=true AND revision=$4 RETURNING "+workspaceOverrideColumns, updatedBy, updatedAt, workspaceID, expected)
	saved, err := scanWorkspaceOverride(row)
	if errors.Is(err, ErrNotFound) {
		return WorkspaceOverride{}, ErrRevisionConflict
	}
	return saved, err
}
