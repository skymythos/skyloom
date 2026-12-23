package documentsync

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_document_sync.sql
var documentSyncMigration string

//go:embed migrations/002_knowledge_tasks.sql
var knowledgeTasksMigration string

//go:embed migrations/003_knowledge_import_tokens.sql
var knowledgeImportTokensMigration string

type PostgresRepository struct {
	pool        *pgxpool.Pool
	writeBudget chan struct{}
}

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, fmt.Errorf("%w: PostgreSQL pool is required", ErrInvalid)
	}
	if pool.Config().MaxConns < 2 {
		return nil, fmt.Errorf("%w: synchronization requires PostgreSQL MaxConns >= 2", ErrInvalid)
	}
	return &PostgresRepository{pool: pool, writeBudget: budgetForPool(pool)}, nil
}

func (r *PostgresRepository) Migrate(ctx context.Context) error {
	if r == nil || r.pool == nil {
		return fmt.Errorf("%w: PostgreSQL repository is unavailable", ErrInvalid)
	}
	if _, err := r.pool.Exec(ctx, documentSyncMigration); err != nil {
		return fmt.Errorf("migrate document sync repository: %w", err)
	}
	if _, err := r.pool.Exec(ctx, knowledgeTasksMigration); err != nil {
		return fmt.Errorf("migrate knowledge sync tasks: %w", err)
	}
	if _, err := r.pool.Exec(ctx, knowledgeImportTokensMigration); err != nil {
		return fmt.Errorf("migrate knowledge import tokens: %w", err)
	}
	return nil
}

const rootColumns = `id,connection_id,provider,workspace_id,project_id,external_root_id,poll_interval_ns,
paused,status,cursor,checkpoint,scan_run_id,revision,last_sync_at,last_success_at,last_error,task_config`
const documentColumns = `id,connection_id,project_id,provider,external_document_id,name,canonical_url,external_revision,
content_sha256,target_document_id,target_revision,state,updated_at,target_scope,content_type`
const membershipColumns = `root_id,document_id,path,parent_external_id,state,missing_full_scans,last_seen_run_id,updated_at`

type rowScanner interface{ Scan(...any) error }

func scanRoot(row rowScanner) (SourceRoot, error) {
	var value SourceRoot
	var poll int64
	err := row.Scan(&value.ID, &value.ConnectionID, &value.Provider, &value.WorkspaceID, &value.ProjectID, &value.ExternalRootID, &poll, &value.Paused, &value.Status, &value.Cursor, &value.Checkpoint, &value.ScanRunID, &value.Revision, &value.LastSyncAt, &value.LastSuccessAt, &value.LastError, &value.Task)
	if errors.Is(err, pgx.ErrNoRows) {
		return SourceRoot{}, ErrNotFound
	}
	if err != nil {
		return SourceRoot{}, fmt.Errorf("scan document source root: %w", err)
	}
	value.PollInterval = time.Duration(poll)
	return value, nil
}
func scanDocument(row rowScanner) (SourceDocument, error) {
	var value SourceDocument
	err := row.Scan(&value.ID, &value.ConnectionID, &value.ProjectID, &value.Provider, &value.ExternalDocumentID, &value.Name, &value.CanonicalURL, &value.ExternalRevision, &value.ContentSHA256, &value.TargetDocumentID, &value.TargetRevision, &value.State, &value.UpdatedAt, &value.TargetScope, &value.ContentType)
	if errors.Is(err, pgx.ErrNoRows) {
		return SourceDocument{}, ErrNotFound
	}
	if err != nil {
		return SourceDocument{}, fmt.Errorf("scan source document: %w", err)
	}
	return value, nil
}
func scanMembership(row rowScanner) (SourceMembership, error) {
	var value SourceMembership
	err := row.Scan(&value.RootID, &value.DocumentID, &value.Path, &value.ParentExternalID, &value.State, &value.MissingFullScans, &value.LastSeenRunID, &value.UpdatedAt)
	if err != nil {
		return SourceMembership{}, fmt.Errorf("scan source membership: %w", err)
	}
	return value, nil
}

func (r *PostgresRepository) GetRoot(ctx context.Context, id string) (SourceRoot, error) {
	return scanRoot(r.pool.QueryRow(ctx, `SELECT `+rootColumns+` FROM document_sync_roots WHERE id=$1`, id))
}
func (r *PostgresRepository) ListRoots(ctx context.Context) ([]SourceRoot, error) {
	rows, err := r.pool.Query(ctx, `SELECT `+rootColumns+` FROM document_sync_roots ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list document source roots: %w", err)
	}
	defer rows.Close()
	values := []SourceRoot{}
	for rows.Next() {
		value, scanErr := scanRoot(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate document source roots: %w", err)
	}
	return values, nil
}

func (r *PostgresRepository) SaveRoot(ctx context.Context, value SourceRoot, expected uint64) (result SourceRoot, err error) {
	err = r.WithRootWrite(ctx, value.ID, func(ctx context.Context) error {
		var saveErr error
		result, saveErr = r.saveRoot(ctx, value, expected)
		return saveErr
	})
	return
}
func (r *PostgresRepository) saveRoot(ctx context.Context, value SourceRoot, expected uint64) (SourceRoot, error) {
	if value.Status == "" {
		value.Status = RootActive
	}
	if err := value.Validate(); err != nil {
		return SourceRoot{}, err
	}
	var row pgx.Row
	if expected == 0 {
		row = r.pool.QueryRow(ctx, `INSERT INTO document_sync_roots(id,connection_id,provider,workspace_id,project_id,external_root_id,poll_interval_ns,paused,status,cursor,checkpoint,scan_run_id,revision,last_sync_at,last_success_at,last_error,task_config) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,1,$13,$14,$15,$16) ON CONFLICT DO NOTHING RETURNING `+rootColumns, value.ID, value.ConnectionID, value.Provider, value.WorkspaceID, value.ProjectID, value.ExternalRootID, int64(value.PollInterval), value.Paused, value.Status, value.Cursor, value.Checkpoint, value.ScanRunID, value.LastSyncAt, value.LastSuccessAt, value.LastError, value.Task)
	} else {
		row = r.pool.QueryRow(ctx, `UPDATE document_sync_roots SET connection_id=$2,provider=$3,workspace_id=$4,project_id=$5,external_root_id=$6,poll_interval_ns=$7,paused=$8,status=$9,cursor=$10,checkpoint=$11,scan_run_id=$12,revision=revision+1,last_sync_at=$13,last_success_at=$14,last_error=$15,task_config=$17,updated_at=now() WHERE id=$1 AND revision=$16 RETURNING `+rootColumns, value.ID, value.ConnectionID, value.Provider, value.WorkspaceID, value.ProjectID, value.ExternalRootID, int64(value.PollInterval), value.Paused, value.Status, value.Cursor, value.Checkpoint, value.ScanRunID, value.LastSyncAt, value.LastSuccessAt, value.LastError, expected, value.Task)
	}
	saved, err := scanRoot(row)
	if errors.Is(err, ErrNotFound) {
		return SourceRoot{}, ErrRevision
	}
	if constraintViolation(err) {
		return SourceRoot{}, ErrInvalid
	}
	if err != nil {
		return SourceRoot{}, fmt.Errorf("save document source root: %w", err)
	}
	return saved, nil
}

func (r *PostgresRepository) FindDocument(ctx context.Context, connectionID, projectID, externalID string) (SourceDocument, error) {
	return scanDocument(r.pool.QueryRow(ctx, `SELECT `+documentColumns+` FROM document_sync_documents WHERE connection_id=$1 AND target_scope=$2 AND external_document_id=$3`, connectionID, projectID, externalID))
}
func (r *PostgresRepository) ListDocuments(ctx context.Context, rootID string) ([]SourceDocument, error) {
	root, err := r.GetRoot(ctx, rootID)
	if errors.Is(err, ErrNotFound) {
		return []SourceDocument{}, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := r.pool.Query(ctx, `SELECT `+prefixedDocumentColumns("d")+` FROM document_sync_documents d JOIN document_sync_memberships m ON m.document_id=d.id WHERE m.root_id=$1 AND d.connection_id=$2 AND d.target_scope=$3 AND d.provider=$4 ORDER BY d.id`, rootID, root.ConnectionID, root.TargetScope(), root.Provider)
	if err != nil {
		return nil, fmt.Errorf("list root documents: %w", err)
	}
	defer rows.Close()
	values := []SourceDocument{}
	for rows.Next() {
		value, scanErr := scanDocument(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) ListRootMemberships(ctx context.Context, rootID string) ([]SourceMembership, error) {
	root, err := r.GetRoot(ctx, rootID)
	if errors.Is(err, ErrNotFound) {
		return []SourceMembership{}, nil
	}
	if err != nil {
		return nil, err
	}
	query := `SELECT m.root_id,m.document_id,m.path,m.parent_external_id,m.state,m.missing_full_scans,m.last_seen_run_id,m.updated_at FROM document_sync_memberships m JOIN document_sync_documents d ON d.id=m.document_id WHERE m.root_id=$1 AND d.connection_id=$2 AND d.target_scope=$3 AND d.provider=$4 ORDER BY m.document_id`
	return r.readMemberships(ctx, query, rootID, root.ConnectionID, root.TargetScope(), root.Provider)
}
func (r *PostgresRepository) ListDocumentMemberships(ctx context.Context, documentID string) ([]SourceMembership, error) {
	return r.readMemberships(ctx, `SELECT `+membershipColumns+` FROM document_sync_memberships WHERE document_id=$1 ORDER BY root_id`, documentID)
}
func (r *PostgresRepository) readMemberships(ctx context.Context, query string, args ...any) ([]SourceMembership, error) {
	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list source memberships: %w", err)
	}
	defer rows.Close()
	values := []SourceMembership{}
	for rows.Next() {
		item, scanErr := scanMembership(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, item)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) Commit(ctx context.Context, request CommitRequest) (result SourceRoot, err error) {
	err = r.WithRootWrite(ctx, request.Root.ID, func(scoped context.Context) error {
		var commitErr error
		result, commitErr = r.commitRoot(scoped, request)
		return commitErr
	})
	return result, err
}

func (r *PostgresRepository) ListRuns(ctx context.Context, rootID string) ([]SyncRun, error) {
	return r.readRuns(ctx, `SELECT id,root_id,status,cursor_before,cursor_after,checkpoint_before,checkpoint_after,full_scan,failure,started_at,finished_at FROM document_sync_runs WHERE root_id=$1 ORDER BY started_at,id`, rootID)
}

func (r *PostgresRepository) readRuns(ctx context.Context, query string, args ...any) ([]SyncRun, error) {
	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list document sync runs: %w", err)
	}
	values := []SyncRun{}
	for rows.Next() {
		var run SyncRun
		var finished *time.Time
		if err := rows.Scan(&run.ID, &run.RootID, &run.Status, &run.CursorBefore, &run.CursorAfter, &run.CheckpointBefore, &run.CheckpointAfter, &run.FullScan, &run.Failure, &run.StartedAt, &finished); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan document sync run: %w", err)
		}
		if finished != nil {
			run.FinishedAt = *finished
		}
		values = append(values, run)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("iterate document sync runs: %w", err)
	}
	rows.Close()
	for index := range values {
		items, itemErr := r.listRunItems(ctx, values[index].ID)
		if itemErr != nil {
			return nil, itemErr
		}
		values[index].Items = items
	}
	return values, nil
}
func (r *PostgresRepository) listRunItems(ctx context.Context, runID string) ([]SyncItem, error) {
	rows, err := r.pool.Query(ctx, `SELECT external_document_id,document_id,path,previous_path,status,reason,error FROM document_sync_run_items WHERE run_id=$1 ORDER BY ordinal`, runID)
	if err != nil {
		return nil, fmt.Errorf("list document sync items: %w", err)
	}
	defer rows.Close()
	values := []SyncItem{}
	for rows.Next() {
		var item SyncItem
		if err := rows.Scan(&item.ExternalDocumentID, &item.DocumentID, &item.Path, &item.PreviousPath, &item.Status, &item.Reason, &item.Error); err != nil {
			return nil, fmt.Errorf("scan document sync item: %w", err)
		}
		values = append(values, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate document sync items: %w", err)
	}
	return values, nil
}

func (r *PostgresRepository) AcquireLease(ctx context.Context, rootID, owner string, now time.Time, duration time.Duration) (Lease, error) {
	if blank(rootID) || blank(owner) || now.IsZero() || duration <= 0 {
		return Lease{}, ErrInvalid
	}
	lease := Lease{RootID: rootID, Owner: owner, Token: randomID("lease"), ExpiresAt: now.UTC().Add(duration)}
	var expires time.Time
	err := r.pool.QueryRow(ctx, `UPDATE document_sync_roots SET lease_owner=$2,lease_token=$3,lease_expires_at=$4 WHERE id=$1 AND (lease_expires_at IS NULL OR lease_expires_at <= $5) RETURNING lease_expires_at`, rootID, owner, lease.Token, lease.ExpiresAt, now.UTC()).Scan(&expires)
	if errors.Is(err, pgx.ErrNoRows) {
		var exists bool
		if checkErr := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM document_sync_roots WHERE id=$1)`, rootID).Scan(&exists); checkErr != nil {
			return Lease{}, checkErr
		}
		if !exists {
			return Lease{}, ErrNotFound
		}
		return Lease{}, ErrLeaseHeld
	}
	if err != nil {
		return Lease{}, fmt.Errorf("acquire document sync lease: %w", err)
	}
	lease.ExpiresAt = expires
	return lease, nil
}
func (r *PostgresRepository) RenewLease(ctx context.Context, lease Lease, now time.Time, duration time.Duration) (Lease, error) {
	if duration <= 0 || now.IsZero() {
		return Lease{}, ErrInvalid
	}
	lease.ExpiresAt = now.UTC().Add(duration)
	tag, err := r.pool.Exec(ctx, `UPDATE document_sync_roots SET lease_expires_at=$4 WHERE id=$1 AND lease_owner=$2 AND lease_token=$3 AND lease_expires_at > $5`, lease.RootID, lease.Owner, lease.Token, lease.ExpiresAt, now.UTC())
	if err != nil {
		return Lease{}, fmt.Errorf("renew document sync lease: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return Lease{}, ErrLeaseLost
	}
	return lease, nil
}
func (r *PostgresRepository) ReleaseLease(ctx context.Context, lease Lease) error {
	tag, err := r.pool.Exec(ctx, `UPDATE document_sync_roots SET lease_owner=NULL,lease_token=NULL,lease_expires_at=NULL WHERE id=$1 AND lease_owner=$2 AND lease_token=$3`, lease.RootID, lease.Owner, lease.Token)
	if err != nil {
		return fmt.Errorf("release document sync lease: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}

func prefixedDocumentColumns(prefix string) string {
	return prefix + `.id,` + prefix + `.connection_id,` + prefix + `.project_id,` + prefix + `.provider,` + prefix + `.external_document_id,` + prefix + `.name,` + prefix + `.canonical_url,` + prefix + `.external_revision,` + prefix + `.content_sha256,` + prefix + `.target_document_id,` + prefix + `.target_revision,` + prefix + `.state,` + prefix + `.updated_at,` + prefix + `.target_scope,` + prefix + `.content_type`
}
func validItemStatus(value ItemStatus) bool {
	return value == ItemImported || value == ItemUpdated || value == ItemUnchanged || value == ItemMoved || value == ItemQuarantined || value == ItemArchived || value == ItemFailed
}
func constraintViolation(err error) bool {
	var pgError *pgconn.PgError
	return errors.As(err, &pgError) && (pgError.Code == "23505" || pgError.Code == "23503" || pgError.Code == "23514")
}

var _ Repository = (*PostgresRepository)(nil)
