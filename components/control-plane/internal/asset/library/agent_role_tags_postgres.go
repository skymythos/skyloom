package assetlibrary

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresAgentRoleTagStore 使用 PostgreSQL 持久化平台公开员工角色标签目录。
type PostgresAgentRoleTagStore struct{ pool *pgxpool.Pool }

// NewPostgresAgentRoleTagStore 创建基于 PostgreSQL 连接池的角色标签存储；建表由 Marketplace repository 的 Migrate 负责。
func NewPostgresAgentRoleTagStore(pool *pgxpool.Pool) *PostgresAgentRoleTagStore {
	return &PostgresAgentRoleTagStore{pool: pool}
}

func (s *PostgresAgentRoleTagStore) ListAgentRoleTags(ctx context.Context) ([]AgentRoleTag, error) {
	if s.pool == nil {
		return nil, ErrInvalid
	}
	rows, err := s.pool.Query(ctx, `SELECT id,label,builtin,customized,sort_order,revision,updated_by,created_at,updated_at FROM marketplace_agent_role_tags ORDER BY sort_order ASC, created_at ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []AgentRoleTag{}
	for rows.Next() {
		item, scanErr := scanAgentRoleTag(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *PostgresAgentRoleTagStore) CreateAgentRoleTag(ctx context.Context, tag AgentRoleTag) (AgentRoleTag, error) {
	if s.pool == nil {
		return AgentRoleTag{}, ErrInvalid
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return AgentRoleTag{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var nextOrder int
	if err = tx.QueryRow(ctx, `SELECT COALESCE(MAX(sort_order), 0) + 10 FROM marketplace_agent_role_tags`).Scan(&nextOrder); err != nil {
		return AgentRoleTag{}, err
	}
	tag.SortOrder = nextOrder
	row := tx.QueryRow(ctx, `INSERT INTO marketplace_agent_role_tags(id,label,builtin,customized,sort_order,revision,updated_by,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING id,label,builtin,customized,sort_order,revision,updated_by,created_at,updated_at`, tag.ID, tag.Label, tag.Builtin, tag.Customized, tag.SortOrder, tag.Revision, tag.UpdatedBy, tag.CreatedAt, tag.UpdatedAt)
	created, err := scanAgentRoleTag(row)
	if err != nil {
		return AgentRoleTag{}, mapAgentRoleTagPGError(err)
	}
	if err = tx.Commit(ctx); err != nil {
		return AgentRoleTag{}, err
	}
	return created, nil
}

func (s *PostgresAgentRoleTagStore) SaveAgentRoleTag(ctx context.Context, id, label string, expectedRevision uint64, updatedBy string, updatedAt time.Time) (AgentRoleTag, error) {
	if s.pool == nil {
		return AgentRoleTag{}, ErrInvalid
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return AgentRoleTag{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	row := tx.QueryRow(ctx, `UPDATE marketplace_agent_role_tags SET label=$2, customized=CASE WHEN builtin THEN TRUE ELSE customized END, revision=revision+1, updated_by=$3, updated_at=$4 WHERE id=$1 AND revision=$5 RETURNING id,label,builtin,customized,sort_order,revision,updated_by,created_at,updated_at`, id, label, updatedBy, updatedAt, expectedRevision)
	saved, err := scanAgentRoleTag(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return AgentRoleTag{}, checkAgentRoleTagPresence(ctx, tx, id)
		}
		return AgentRoleTag{}, mapAgentRoleTagPGError(err)
	}
	if err = tx.Commit(ctx); err != nil {
		return AgentRoleTag{}, err
	}
	return saved, nil
}

func (s *PostgresAgentRoleTagStore) DeleteAgentRoleTag(ctx context.Context, id string, expectedRevision uint64) error {
	if s.pool == nil {
		return ErrInvalid
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	query := `DELETE FROM marketplace_agent_role_tags WHERE id=$1`
	args := []any{id}
	if expectedRevision > 0 {
		query = `DELETE FROM marketplace_agent_role_tags WHERE id=$1 AND revision=$2`
		args = append(args, expectedRevision)
	}
	command, err := tx.Exec(ctx, query, args...)
	if err != nil {
		return err
	}
	if command.RowsAffected() != 1 {
		if expectedRevision == 0 {
			return ErrNotFound
		}
		return checkAgentRoleTagPresence(ctx, tx, id)
	}
	return tx.Commit(ctx)
}

func scanAgentRoleTag(row pgx.Row) (AgentRoleTag, error) {
	var tag AgentRoleTag
	err := row.Scan(&tag.ID, &tag.Label, &tag.Builtin, &tag.Customized, &tag.SortOrder, &tag.Revision, &tag.UpdatedBy, &tag.CreatedAt, &tag.UpdatedAt)
	return tag, err
}

func checkAgentRoleTagPresence(ctx context.Context, tx pgx.Tx, id string) error {
	var exists int
	err := tx.QueryRow(ctx, `SELECT 1 FROM marketplace_agent_role_tags WHERE id=$1`, id).Scan(&exists)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return ErrRevisionConflict
}

func mapAgentRoleTagPGError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return ErrNameExists
	}
	return err
}
