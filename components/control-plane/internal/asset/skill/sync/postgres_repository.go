package skillsync

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_skill_sync.sql
var skillSyncMigration string

//go:embed migrations/002_owned_credentials.sql
var skillSyncAuthorizationMigration string

//go:embed migrations/003_retire_personal_scope.sql
var skillSyncScopeMigration string

type PostgresRepository struct {
	pool *pgxpool.Pool
}

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, fmt.Errorf("%w: PostgreSQL pool is required", ErrInvalid)
	}
	return &PostgresRepository{pool: pool}, nil
}

func (r *PostgresRepository) Migrate(ctx context.Context) error {
	if r == nil || r.pool == nil {
		return fmt.Errorf("%w: PostgreSQL repository is unavailable", ErrInvalid)
	}
	if _, err := r.pool.Exec(ctx, skillSyncMigration+"\n"+skillSyncAuthorizationMigration+"\n"+skillSyncScopeMigration); err != nil {
		return fmt.Errorf("migrate skill sync repository: %w", err)
	}
	return nil
}

const sourceColumns = `id,git_service_id,repository,git_ref,discovery_root,include_paths,exclude_patterns,
scope,workspace_id,owner_user_id,owner,poll_interval_ns,paused,revision,last_sync_at,last_success_at,last_error,credential_source,credential_owner_user_id`

type rowScanner interface {
	Scan(...any) error
}

func scanSource(row rowScanner) (Source, error) {
	var (
		value                Source
		includeJSON          []byte
		excludeJSON          []byte
		workspaceID          *string
		pollIntervalNanosecs int64
	)
	err := row.Scan(&value.ID, &value.GitServiceID, &value.Repository, &value.Ref, &value.DiscoveryRoot,
		&includeJSON, &excludeJSON, &value.Scope, &workspaceID, &value.OwnerUserID, &value.Owner, &pollIntervalNanosecs, &value.Paused,
		&value.Revision, &value.LastSyncAt, &value.LastSuccessAt, &value.LastError, &value.CredentialSource, &value.CredentialOwnerUserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Source{}, ErrNotFound
	}
	if err != nil {
		return Source{}, fmt.Errorf("scan skill source: %w", err)
	}
	if workspaceID != nil {
		value.WorkspaceID = *workspaceID
	}
	if err := json.Unmarshal(includeJSON, &value.IncludePaths); err != nil {
		return Source{}, fmt.Errorf("decode skill source include paths: %w", err)
	}
	if err := json.Unmarshal(excludeJSON, &value.ExcludePatterns); err != nil {
		return Source{}, fmt.Errorf("decode skill source exclude patterns: %w", err)
	}
	value.PollInterval = time.Duration(pollIntervalNanosecs)
	return value, nil
}

func (r *PostgresRepository) GetSource(ctx context.Context, id string) (Source, error) {
	return scanSource(r.pool.QueryRow(ctx, `SELECT `+sourceColumns+` FROM skill_sync_sources WHERE id=$1`, id))
}

func (r *PostgresRepository) ListSources(ctx context.Context) ([]Source, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+sourceColumns+` FROM skill_sync_sources ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list skill sources: %w", err)
	}
	defer rows.Close()
	values := []Source{}
	for rows.Next() {
		value, scanErr := scanSource(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate skill sources: %w", err)
	}
	return values, nil
}

func (r *PostgresRepository) SaveSource(ctx context.Context, value Source, expected uint64) (Source, error) {
	if err := value.Validate(); err != nil {
		return Source{}, err
	}
	includeJSON, excludeJSON, err := sourcePatterns(value)
	if err != nil {
		return Source{}, err
	}
	workspaceID := nullableWorkspace(value)
	var row pgx.Row
	if expected == 0 {
		row = r.pool.QueryRow(ctx, `INSERT INTO skill_sync_sources
(id,git_service_id,repository,git_ref,discovery_root,include_paths,exclude_patterns,scope,workspace_id,owner_user_id,owner,poll_interval_ns,paused,revision,last_sync_at,last_success_at,last_error,credential_source,credential_owner_user_id)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,1,$14,$15,$16,$17,$18)
ON CONFLICT DO NOTHING RETURNING `+sourceColumns,
			value.ID, value.GitServiceID, value.Repository, value.Ref, value.DiscoveryRoot, includeJSON, excludeJSON,
			value.Scope, workspaceID, value.OwnerUserID, value.Owner, int64(value.PollInterval), value.Paused, value.LastSyncAt, value.LastSuccessAt, value.LastError, value.CredentialSource, value.CredentialOwnerUserID)
	} else {
		row = r.pool.QueryRow(ctx, `UPDATE skill_sync_sources SET
git_service_id=$2,repository=$3,git_ref=$4,discovery_root=$5,include_paths=$6,exclude_patterns=$7,
scope=$8,workspace_id=$9,owner_user_id=$10,owner=$11,poll_interval_ns=$12,paused=$13,revision=revision+1,last_sync_at=$14,last_success_at=$15,last_error=$16,credential_source=$18,credential_owner_user_id=$19,updated_at=now()
WHERE id=$1 AND revision=$17 RETURNING `+sourceColumns,
			value.ID, value.GitServiceID, value.Repository, value.Ref, value.DiscoveryRoot, includeJSON, excludeJSON,
			value.Scope, workspaceID, value.OwnerUserID, value.Owner, int64(value.PollInterval), value.Paused, value.LastSyncAt, value.LastSuccessAt, value.LastError, expected, value.CredentialSource, value.CredentialOwnerUserID)
	}
	saved, err := scanSource(row)
	if errors.Is(err, ErrNotFound) {
		return Source{}, ErrRevision
	}
	if isConstraintViolation(err) {
		return Source{}, ErrInvalid
	}
	if err != nil {
		return Source{}, fmt.Errorf("save skill source: %w", err)
	}
	return saved, nil
}

func (r *PostgresRepository) ListBindings(ctx context.Context, sourceID string) ([]Binding, error) {
	rows, err := r.pool.Query(ctx, `SELECT source_id,capability_id,path,name,state,resolved_commit,bundle_sha256,version,updated_at
FROM skill_sync_bindings WHERE source_id=$1 ORDER BY path`, sourceID)
	if err != nil {
		return nil, fmt.Errorf("list skill source bindings: %w", err)
	}
	defer rows.Close()
	values := []Binding{}
	for rows.Next() {
		var value Binding
		if err := rows.Scan(&value.SourceID, &value.CapabilityID, &value.Path, &value.Name, &value.State,
			&value.ResolvedCommit, &value.BundleSHA256, &value.Version, &value.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan skill source binding: %w", err)
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate skill source bindings: %w", err)
	}
	return values, nil
}

func (r *PostgresRepository) CommitSync(ctx context.Context, source Source, bindings []Binding, run SyncRun, expected uint64) error {
	if err := source.Validate(); err != nil {
		return err
	}
	if run.ID == "" || run.SourceID != source.ID || run.StartedAt.IsZero() || run.FinishedAt.IsZero() || run.FinishedAt.Before(run.StartedAt) {
		return fmt.Errorf("%w: incomplete sync run", ErrInvalid)
	}
	includeJSON, excludeJSON, err := sourcePatterns(source)
	if err != nil {
		return err
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin skill sync commit: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var current uint64
	if err := tx.QueryRow(ctx, `SELECT revision FROM skill_sync_sources WHERE id=$1 FOR UPDATE`, source.ID).Scan(&current); errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return fmt.Errorf("lock skill source: %w", err)
	}
	if current != expected {
		return ErrRevision
	}
	tag, err := tx.Exec(ctx, `UPDATE skill_sync_sources SET
git_service_id=$2,repository=$3,git_ref=$4,discovery_root=$5,include_paths=$6,exclude_patterns=$7,
scope=$8,workspace_id=$9,owner_user_id=$10,owner=$11,poll_interval_ns=$12,paused=$13,revision=revision+1,last_sync_at=$14,last_success_at=$15,last_error=$16,updated_at=now()
WHERE id=$1 AND revision=$17`, source.ID, source.GitServiceID, source.Repository, source.Ref, source.DiscoveryRoot,
		includeJSON, excludeJSON, source.Scope, nullableWorkspace(source), source.OwnerUserID, source.Owner, int64(source.PollInterval), source.Paused,
		source.LastSyncAt, source.LastSuccessAt, source.LastError, expected)
	if err != nil {
		return fmt.Errorf("update synchronized skill source: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrRevision
	}
	if _, err := tx.Exec(ctx, `DELETE FROM skill_sync_bindings WHERE source_id=$1`, source.ID); err != nil {
		return fmt.Errorf("replace skill source bindings: %w", err)
	}
	if err := insertSkillSyncBindingsBatch(ctx, tx, source.ID, bindings); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO skill_sync_runs(id,source_id,resolved_commit,started_at,finished_at)
VALUES ($1,$2,$3,$4,$5)`, run.ID, run.SourceID, run.ResolvedCommit, run.StartedAt, run.FinishedAt); err != nil {
		if isConstraintViolation(err) {
			return fmt.Errorf("%w: duplicate or invalid sync run", ErrInvalid)
		}
		return fmt.Errorf("write skill sync run: %w", err)
	}
	if err := insertSkillSyncRunItemsBatch(ctx, tx, run.ID, run.Items); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit skill sync: %w", err)
	}
	return nil
}

func insertSkillSyncBindingsBatch(ctx context.Context, tx pgx.Tx, sourceID string, bindings []Binding) error {
	if len(bindings) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, binding := range bindings {
		if err := validateSkillSyncBinding(sourceID, binding); err != nil {
			return err
		}
		batch.Queue(`INSERT INTO skill_sync_bindings
(source_id,path,capability_id,name,state,resolved_commit,bundle_sha256,version,updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, binding.SourceID, binding.Path, binding.CapabilityID, binding.Name,
			binding.State, binding.ResolvedCommit, binding.BundleSHA256, binding.Version, binding.UpdatedAt)
	}
	results := tx.SendBatch(ctx, batch)
	for range bindings {
		_, err := results.Exec()
		if err == nil {
			continue
		}
		_ = results.Close()
		return skillSyncBindingWriteError(err)
	}
	return results.Close()
}

func validateSkillSyncBinding(sourceID string, binding Binding) error {
	if binding.SourceID != sourceID || binding.Path == "" || binding.CapabilityID == "" || binding.Name == "" || binding.UpdatedAt.IsZero() {
		return fmt.Errorf("%w: incomplete skill source binding", ErrInvalid)
	}
	return nil
}

func skillSyncBindingWriteError(err error) error {
	if isConstraintViolation(err) {
		return fmt.Errorf("%w: invalid or duplicate skill source binding", ErrInvalid)
	}
	return fmt.Errorf("write skill source binding: %w", err)
}

func insertSkillSyncRunItemsBatch(ctx context.Context, tx pgx.Tx, runID string, items []SyncItem) error {
	if len(items) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for ordinal, item := range items {
		if item.Path == "" || !validItemStatus(item.Status) {
			return fmt.Errorf("%w: incomplete sync item", ErrInvalid)
		}
		batch.Queue(`INSERT INTO skill_sync_run_items
(run_id,ordinal,path,name,capability_id,version,status,reason,error) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
			runID, ordinal, item.Path, item.Name, item.CapabilityID, item.Version, item.Status, item.Reason, item.Error)
	}
	results := tx.SendBatch(ctx, batch)
	for range items {
		if _, err := results.Exec(); err != nil {
			_ = results.Close()
			return fmt.Errorf("write skill sync item: %w", err)
		}
	}
	return results.Close()
}

func (r *PostgresRepository) ListRuns(ctx context.Context, sourceID string) ([]SyncRun, error) {
	rows, err := r.pool.Query(ctx, `SELECT id,source_id,resolved_commit,started_at,finished_at
FROM skill_sync_runs WHERE source_id=$1 ORDER BY started_at,id`, sourceID)
	if err != nil {
		return nil, fmt.Errorf("list skill sync runs: %w", err)
	}
	runs := []SyncRun{}
	for rows.Next() {
		var run SyncRun
		if err := rows.Scan(&run.ID, &run.SourceID, &run.ResolvedCommit, &run.StartedAt, &run.FinishedAt); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan skill sync run: %w", err)
		}
		runs = append(runs, run)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("iterate skill sync runs: %w", err)
	}
	rows.Close()
	for index := range runs {
		items, err := r.listRunItems(ctx, runs[index].ID)
		if err != nil {
			return nil, err
		}
		runs[index].Items = items
	}
	return runs, nil
}

func (r *PostgresRepository) listRunItems(ctx context.Context, runID string) ([]SyncItem, error) {
	rows, err := r.pool.Query(ctx, `SELECT path,name,capability_id,version,status,reason,error
FROM skill_sync_run_items WHERE run_id=$1 ORDER BY ordinal`, runID)
	if err != nil {
		return nil, fmt.Errorf("list skill sync items: %w", err)
	}
	defer rows.Close()
	items := []SyncItem{}
	for rows.Next() {
		var item SyncItem
		if err := rows.Scan(&item.Path, &item.Name, &item.CapabilityID, &item.Version, &item.Status, &item.Reason, &item.Error); err != nil {
			return nil, fmt.Errorf("scan skill sync item: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate skill sync items: %w", err)
	}
	return items, nil
}

func sourcePatterns(source Source) ([]byte, []byte, error) {
	includeJSON, err := json.Marshal(source.IncludePaths)
	if err != nil {
		return nil, nil, fmt.Errorf("encode skill source include paths: %w", err)
	}
	excludeJSON, err := json.Marshal(source.ExcludePatterns)
	if err != nil {
		return nil, nil, fmt.Errorf("encode skill source exclude patterns: %w", err)
	}
	return includeJSON, excludeJSON, nil
}

func nullableWorkspace(source Source) any {
	if source.WorkspaceID == "" {
		return nil
	}
	return source.WorkspaceID
}

func validItemStatus(status ItemStatus) bool {
	return status == ItemPublished || status == ItemUnchanged || status == ItemFailed || status == ItemRemoved
}

func isConstraintViolation(err error) bool {
	var pgError *pgconn.PgError
	return errors.As(err, &pgError) && (pgError.Code == "23505" || pgError.Code == "23503" || pgError.Code == "23514")
}

var _ Repository = (*PostgresRepository)(nil)
