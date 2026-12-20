package skybotcapabilities

import (
	"context"
	_ "embed"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_skybot_capabilities.sql
var schemaSQL string

// PostgresRepository 将 SkyBot 已安装能力清单和单调版本存储在 PostgreSQL。
type PostgresRepository struct {
	pool *pgxpool.Pool
}

// NewPostgresRepository 创建基于 PostgreSQL 的 SkyBot 能力安装仓储。
func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

// Migrate 幂等创建 SkyBot 已安装能力表与索引。
func (r *PostgresRepository) Migrate(ctx context.Context) error {
	if r == nil || r.pool == nil {
		return ErrUnavailable
	}
	return r.withTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('fusion.skybot_capabilities_schema', 0))`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, schemaSQL)
		return err
	})
}

func (r *PostgresRepository) List(ctx context.Context, userID string) ([]InstalledCapabilityRecord, uint64, error) {
	if r == nil || r.pool == nil {
		return nil, 0, ErrUnavailable
	}
	var revision uint64
	err := r.pool.QueryRow(ctx, `SELECT revision FROM skybot_capability_revisions WHERE user_id=$1`, userID).Scan(&revision)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, err
	}
	rows, err := r.pool.Query(ctx, `
		SELECT user_id, kind, capability_id, source_type, origin_workspace_id, enabled, installed_at, updated_at
		FROM skybot_installed_capabilities
		WHERE user_id=$1
		ORDER BY installed_at ASC, kind ASC, capability_id ASC`, userID)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	records := []InstalledCapabilityRecord{}
	for rows.Next() {
		var item InstalledCapabilityRecord
		if scanErr := rows.Scan(&item.UserID, &item.Kind, &item.CapabilityID, &item.SourceType, &item.OriginWorkspaceID, &item.Enabled, &item.InstalledAt, &item.UpdatedAt); scanErr != nil {
			return nil, 0, scanErr
		}
		records = append(records, item)
	}
	return records, revision, rows.Err()
}

func (r *PostgresRepository) Upsert(ctx context.Context, record InstalledCapabilityRecord) (uint64, error) {
	var revision uint64
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO skybot_installed_capabilities (user_id, kind, capability_id, source_type, origin_workspace_id, enabled, installed_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			ON CONFLICT (user_id, kind, capability_id)
			DO UPDATE SET source_type=EXCLUDED.source_type, origin_workspace_id=EXCLUDED.origin_workspace_id, enabled=EXCLUDED.enabled, updated_at=EXCLUDED.updated_at`,
			record.UserID, record.Kind, record.CapabilityID, record.SourceType, record.OriginWorkspaceID, record.Enabled, record.InstalledAt, record.UpdatedAt); err != nil {
			return err
		}
		var bumpErr error
		revision, bumpErr = bumpRevisionTx(ctx, tx, record.UserID, record.UpdatedAt)
		return bumpErr
	})
	return revision, err
}

func (r *PostgresRepository) SetEnabled(ctx context.Context, userID, kind, capabilityID string, enabled bool, now time.Time) (uint64, error) {
	var revision uint64
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			UPDATE skybot_installed_capabilities
			SET enabled=$4, updated_at=$5
			WHERE user_id=$1 AND kind=$2 AND capability_id=$3`, userID, kind, capabilityID, enabled, now)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		revision, err = bumpRevisionTx(ctx, tx, userID, now)
		return err
	})
	return revision, err
}

func (r *PostgresRepository) Delete(ctx context.Context, userID, kind, capabilityID string, now time.Time) (uint64, bool, error) {
	var revision uint64
	var removed bool
	err := r.withTx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM skybot_installed_capabilities WHERE user_id=$1 AND kind=$2 AND capability_id=$3`, userID, kind, capabilityID)
		if err != nil {
			return err
		}
		removed = tag.RowsAffected() > 0
		if !removed {
			err = tx.QueryRow(ctx, `SELECT revision FROM skybot_capability_revisions WHERE user_id=$1`, userID).Scan(&revision)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return err
		}
		revision, err = bumpRevisionTx(ctx, tx, userID, now)
		return err
	})
	return revision, removed, err
}

func bumpRevisionTx(ctx context.Context, tx pgx.Tx, userID string, now time.Time) (uint64, error) {
	var revision uint64
	err := tx.QueryRow(ctx, `
		INSERT INTO skybot_capability_revisions (user_id, revision, updated_at)
		VALUES ($1, 1, $2)
		ON CONFLICT (user_id)
		DO UPDATE SET revision = skybot_capability_revisions.revision + 1, updated_at = EXCLUDED.updated_at
		RETURNING revision`, userID, now).Scan(&revision)
	return revision, err
}

func (r *PostgresRepository) withTx(ctx context.Context, fn func(pgx.Tx) error) error {
	if r == nil || r.pool == nil {
		return ErrUnavailable
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
