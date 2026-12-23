package e2bpool

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var e2bPoolMigrationsFS embed.FS

func runE2BPoolMigrations(ctx context.Context, query pgQuerier) error {
	entries, err := fs.ReadDir(e2bPoolMigrationsFS, "migrations")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		sqlBytes, err := e2bPoolMigrationsFS.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		if _, err := query.Exec(ctx, string(sqlBytes)); err != nil {
			return err
		}
	}
	return nil
}

type pgQuerier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

// PostgresTemplateRepository stores template sync state in PostgreSQL cluster_template_releases.
type PostgresTemplateRepository struct {
	query pgQuerier
}

// NewPostgresTemplateRepository returns a PostgreSQL-backed TemplateRepository.
func NewPostgresTemplateRepository(pool *pgxpool.Pool) *PostgresTemplateRepository {
	return &PostgresTemplateRepository{query: pool}
}

// Migrate applies all e2bpool SQL migrations (cluster_template_releases and e2b_sandbox_tokens).
func (r *PostgresTemplateRepository) Migrate(ctx context.Context) error {
	return runE2BPoolMigrations(ctx, r.query)
}

// UpsertRelease atomically records the current template state for (clusterID, logicalKey, imageDigest).
func (r *PostgresTemplateRepository) UpsertRelease(ctx context.Context, rel TemplateRelease) error {
	const stmt = `
INSERT INTO cluster_template_releases (cluster_id, logical_template_key, e2b_template_id, image_digest, state, last_error, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (cluster_id, logical_template_key, image_digest)
DO UPDATE SET e2b_template_id = EXCLUDED.e2b_template_id,
              state = EXCLUDED.state,
              last_error = EXCLUDED.last_error,
              updated_at = EXCLUDED.updated_at`
	_, err := r.query.Exec(ctx, stmt,
		rel.ClusterID, rel.LogicalTemplateKey, rel.E2BTemplateID, rel.ImageDigest,
		string(rel.State), rel.LastError, rel.UpdatedAt.UTC(),
	)
	return err
}

// GetRelease fetches an exact (clusterID, logicalKey, imageDigest) row.
func (r *PostgresTemplateRepository) GetRelease(ctx context.Context, clusterID, logicalKey, imageDigest string) (TemplateRelease, bool, error) {
	const stmt = `
SELECT cluster_id, logical_template_key, e2b_template_id, image_digest, state, last_error, updated_at
FROM cluster_template_releases
WHERE cluster_id = $1 AND logical_template_key = $2 AND image_digest = $3`
	return scanRelease(r.query.QueryRow(ctx, stmt, clusterID, logicalKey, imageDigest))
}

// FindReadyByKey fetches the most recently updated ready release for (clusterID, logicalKey).
func (r *PostgresTemplateRepository) FindReadyByKey(ctx context.Context, clusterID, logicalKey string) (TemplateRelease, bool, error) {
	const stmt = `
SELECT cluster_id, logical_template_key, e2b_template_id, image_digest, state, last_error, updated_at
FROM cluster_template_releases
WHERE cluster_id = $1 AND logical_template_key = $2 AND state = 'ready'
ORDER BY updated_at DESC
LIMIT 1`
	return scanRelease(r.query.QueryRow(ctx, stmt, clusterID, logicalKey))
}

func scanRelease(row pgx.Row) (TemplateRelease, bool, error) {
	var rel TemplateRelease
	var state string
	err := row.Scan(
		&rel.ClusterID,
		&rel.LogicalTemplateKey,
		&rel.E2BTemplateID,
		&rel.ImageDigest,
		&state,
		&rel.LastError,
		&rel.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return TemplateRelease{}, false, nil
	}
	if err != nil {
		return TemplateRelease{}, false, err
	}
	rel.State = TemplateState(state)
	return rel, true, nil
}
