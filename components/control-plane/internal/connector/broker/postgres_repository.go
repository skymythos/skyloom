package connectorbroker

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

type PostgresRepository struct{ pool *pgxpool.Pool }

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, ErrInvalid
	}
	return &PostgresRepository{pool: pool}, nil
}

func (r *PostgresRepository) Migrate(ctx context.Context) error {
	entries, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		body, readErr := migrations.ReadFile("migrations/" + entry.Name())
		if readErr != nil {
			return readErr
		}
		if _, err = r.pool.Exec(ctx, string(body)); err != nil {
			return fmt.Errorf("migrate connector broker %s: %w", entry.Name(), err)
		}
	}
	return nil
}

const snapshotColumns = `task_id,source_id,provider,connection_id,grant_revision,external_document_id,canonical_url,external_revision,title,markdown,sha256,actor_id,frozen_at,revision`

func (r *PostgresRepository) GetSnapshot(ctx context.Context, taskID, sourceID string) (SourceSnapshot, error) {
	return scanSnapshot(r.pool.QueryRow(ctx, `SELECT `+snapshotColumns+` FROM connector_broker.source_snapshots WHERE task_id=$1 AND source_id=$2`, taskID, sourceID))
}

func (r *PostgresRepository) CreateSnapshot(ctx context.Context, value SourceSnapshot) (SourceSnapshot, error) {
	_, err := r.pool.Exec(ctx, `INSERT INTO connector_broker.source_snapshots (`+snapshotColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) ON CONFLICT(task_id,source_id) DO NOTHING`, value.TaskID, value.SourceID, value.Provider, value.ConnectionID, value.GrantRevision, value.ExternalDocumentID, value.CanonicalURL, value.ExternalRevision, value.Title, value.Markdown, value.SHA256, value.ActorID, value.FrozenAt, value.Revision)
	if err != nil {
		return SourceSnapshot{}, err
	}
	return r.GetSnapshot(ctx, value.TaskID, value.SourceID)
}

type scanner interface{ Scan(...any) error }

func scanSnapshot(row scanner) (SourceSnapshot, error) {
	var value SourceSnapshot
	if err := row.Scan(&value.TaskID, &value.SourceID, &value.Provider, &value.ConnectionID, &value.GrantRevision, &value.ExternalDocumentID, &value.CanonicalURL, &value.ExternalRevision, &value.Title, &value.Markdown, &value.SHA256, &value.ActorID, &value.FrozenAt, &value.Revision); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return SourceSnapshot{}, ErrNotFound
		}
		return SourceSnapshot{}, err
	}
	return value, nil
}

var _ Repository = (*PostgresRepository)(nil)
