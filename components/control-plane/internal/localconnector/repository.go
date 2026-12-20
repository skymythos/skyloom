package localconnector

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/locksession"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

type Repository interface {
	CreatePairing(ctx context.Context, userID, codeHash string, expiresAt, now time.Time) error
	ConsumePairingAndUpsertBinding(ctx context.Context, codeHash string, binding Binding, now time.Time) (Binding, error)
	GetBinding(ctx context.Context, userID string) (Binding, error)
	FindBindingByTokenHash(ctx context.Context, tokenHash string) (Binding, error)
	UpdatePresence(ctx context.Context, userID string, online bool, seenAt time.Time) error
	SaveWorkspaces(ctx context.Context, userID string, expectedRevision uint64, dirs []DispatchedDirectory, now time.Time) (Binding, error)
	DeleteBinding(ctx context.Context, userID string) error
	DisableBinding(ctx context.Context, userID, reason string, now time.Time) error
	SaveImportStaging(ctx context.Context, staging ImportStaging) (ImportStaging, error)
	GetImportStaging(ctx context.Context, userID string, now time.Time) (ImportStaging, error)
	ClearImportStaging(ctx context.Context, userID string) error
	CreateOrAttachJob(ctx context.Context, job Job, now time.Time) (Job, error)
	FindActiveJob(ctx context.Context, userID, turnID, directoryID, command, argsSHA256 string) (Job, error)
	GetJob(ctx context.Context, userID, jobID string) (Job, error)
	ListJobs(ctx context.Context, userID string, filter JobListFilter) ([]Job, error)
	ApplyJobStatus(ctx context.Context, userID string, payload JobStatusPayload, leaseTTL time.Duration, now time.Time) (Job, error)
	CancelUserActiveJobs(ctx context.Context, userID, reason string, now time.Time) error
}

type PostgresRepository struct {
	pool *pgxpool.Pool
}

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{pool: pool}
}

func (r *PostgresRepository) Migrate(ctx context.Context) error {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return fmt.Errorf("read localconnector migrations: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		sqlBytes, readErr := migrationFiles.ReadFile("migrations/" + entry.Name())
		if readErr != nil {
			return fmt.Errorf("read localconnector migration %s: %w", entry.Name(), readErr)
		}
		if _, execErr := r.pool.Exec(ctx, string(sqlBytes)); execErr != nil {
			return fmt.Errorf("apply localconnector migration %s: %w", entry.Name(), execErr)
		}
	}
	return nil
}

func (r *PostgresRepository) CreatePairing(ctx context.Context, userID, codeHash string, expiresAt, now time.Time) error {
	q := locksession.Query(ctx, r.pool)
	if _, err := q.Exec(ctx, "DELETE FROM local_connector_pairings WHERE user_id=$1 AND (consumed_at IS NOT NULL OR expires_at <= $2)", userID, now); err != nil {
		return err
	}
	_, err := q.Exec(ctx, "INSERT INTO local_connector_pairings(code_hash, user_id, expires_at, created_at) VALUES($1, $2, $3, $4)", codeHash, userID, expiresAt, now)
	return err
}

const bindingColumns = "user_id::text, device_id, device_name, os, arch, version, token_hash, dispatched_directories_json, revision, online, last_seen_at, disabled_reason, created_at, updated_at"

func scanBinding(row interface{ Scan(...any) error }) (Binding, error) {
	var b Binding
	var rawDirs []byte
	err := row.Scan(&b.UserID, &b.DeviceID, &b.DeviceName, &b.OS, &b.Arch, &b.Version, &b.TokenHash, &rawDirs, &b.Revision, &b.Online, &b.LastSeenAt, &b.DisabledReason, &b.CreatedAt, &b.UpdatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Binding{}, ErrNotFound
		}
		return Binding{}, err
	}
	if len(rawDirs) > 0 {
		_ = json.Unmarshal(rawDirs, &b.DispatchedDirectories)
	}
	if b.DispatchedDirectories == nil {
		b.DispatchedDirectories = []DispatchedDirectory{}
	}
	return b, nil
}

func (r *PostgresRepository) ConsumePairingAndUpsertBinding(ctx context.Context, codeHash string, binding Binding, now time.Time) (Binding, error) {
	q := locksession.Query(ctx, r.pool)
	var userID string
	err := q.QueryRow(ctx, "UPDATE local_connector_pairings SET consumed_at=$2 WHERE code_hash=$1 AND consumed_at IS NULL AND expires_at > $2 RETURNING user_id::text", codeHash, now).Scan(&userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Binding{}, ErrPairingInvalid
		}
		return Binding{}, err
	}
	dirsJSON, err := json.Marshal([]DispatchedDirectory{})
	if err != nil {
		return Binding{}, err
	}
	return scanBinding(q.QueryRow(ctx,
		"INSERT INTO local_connector_bindings(user_id, device_id, device_name, os, arch, version, token_hash, dispatched_directories_json, revision, online, last_seen_at, disabled_reason, created_at, updated_at) "+
			"VALUES($1, $2, $3, $4, $5, $6, $7, $8, 1, false, NULL, '', $9, $9) "+
			"ON CONFLICT (user_id) DO UPDATE SET device_id=EXCLUDED.device_id, device_name=EXCLUDED.device_name, os=EXCLUDED.os, arch=EXCLUDED.arch, version=EXCLUDED.version, token_hash=EXCLUDED.token_hash, revision=local_connector_bindings.revision+1, online=false, disabled_reason='', updated_at=$9 "+
			"RETURNING "+bindingColumns,
		userID, binding.DeviceID, binding.DeviceName, binding.OS, binding.Arch, binding.Version, binding.TokenHash, dirsJSON, now))
}

func (r *PostgresRepository) GetBinding(ctx context.Context, userID string) (Binding, error) {
	return scanBinding(locksession.Query(ctx, r.pool).QueryRow(ctx, "SELECT "+bindingColumns+" FROM local_connector_bindings WHERE user_id=$1", userID))
}

func (r *PostgresRepository) FindBindingByTokenHash(ctx context.Context, tokenHash string) (Binding, error) {
	if tokenHash == "" {
		return Binding{}, ErrNotFound
	}
	return scanBinding(locksession.Query(ctx, r.pool).QueryRow(ctx, "SELECT "+bindingColumns+" FROM local_connector_bindings WHERE token_hash=$1", tokenHash))
}

func (r *PostgresRepository) UpdatePresence(ctx context.Context, userID string, online bool, seenAt time.Time) error {
	_, err := locksession.Query(ctx, r.pool).Exec(ctx, "UPDATE local_connector_bindings SET online=$2, last_seen_at=$3, updated_at=$3 WHERE user_id=$1 AND token_hash <> ''", userID, online, seenAt)
	return err
}

func (r *PostgresRepository) SaveWorkspaces(ctx context.Context, userID string, expectedRevision uint64, dirs []DispatchedDirectory, now time.Time) (Binding, error) {
	dirsJSON, err := json.Marshal(dirs)
	if err != nil {
		return Binding{}, err
	}
	saved, err := scanBinding(locksession.Query(ctx, r.pool).QueryRow(ctx,
		"UPDATE local_connector_bindings SET dispatched_directories_json=$3, revision=revision+1, updated_at=$4 WHERE user_id=$1 AND revision=$2 AND token_hash <> '' RETURNING "+bindingColumns,
		userID, expectedRevision, dirsJSON, now))
	if errors.Is(err, ErrNotFound) {
		if _, getErr := r.GetBinding(ctx, userID); errors.Is(getErr, ErrNotFound) {
			return Binding{}, ErrNotFound
		}
		return Binding{}, ErrRevisionConflict
	}
	return saved, err
}

func (r *PostgresRepository) DeleteBinding(ctx context.Context, userID string) error {
	_, err := locksession.Query(ctx, r.pool).Exec(ctx, "DELETE FROM local_connector_bindings WHERE user_id=$1", userID)
	return err
}

func (r *PostgresRepository) DisableBinding(ctx context.Context, userID, reason string, now time.Time) error {
	_, err := locksession.Query(ctx, r.pool).Exec(ctx,
		"UPDATE local_connector_bindings SET token_hash='', online=false, disabled_reason=$2, revision=revision+1, updated_at=$3 WHERE user_id=$1",
		userID, reason, now)
	return err
}

func scanImportStaging(row interface{ Scan(...any) error }) (ImportStaging, error) {
	var st ImportStaging
	var rawManifest []byte
	err := row.Scan(&st.UserID, &st.StagingID, &st.DeviceName, &rawManifest, &st.ExpiresAt, &st.CreatedAt)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ImportStaging{}, ErrNotFound
		}
		return ImportStaging{}, err
	}
	count, err := countImportManifestItems(rawManifest)
	if err != nil {
		return ImportStaging{}, err
	}
	st.Manifest = append(json.RawMessage(nil), rawManifest...)
	st.ItemCount = count
	return st, nil
}

func (r *PostgresRepository) SaveImportStaging(ctx context.Context, staging ImportStaging) (ImportStaging, error) {
	return scanImportStaging(locksession.Query(ctx, r.pool).QueryRow(ctx,
		"INSERT INTO local_connector_import_stagings(user_id, staging_id, device_name, manifest_json, expires_at, created_at) "+
			"VALUES($1, $2, $3, $4, $5, $6) "+
			"ON CONFLICT (user_id) DO UPDATE SET staging_id=EXCLUDED.staging_id, device_name=EXCLUDED.device_name, manifest_json=EXCLUDED.manifest_json, expires_at=EXCLUDED.expires_at, created_at=EXCLUDED.created_at "+
			"RETURNING user_id::text, staging_id, device_name, manifest_json, expires_at, created_at",
		staging.UserID, staging.StagingID, staging.DeviceName, []byte(staging.Manifest), staging.ExpiresAt, staging.CreatedAt))
}

func (r *PostgresRepository) GetImportStaging(ctx context.Context, userID string, now time.Time) (ImportStaging, error) {
	return scanImportStaging(locksession.Query(ctx, r.pool).QueryRow(ctx,
		"SELECT user_id::text, staging_id, device_name, manifest_json, expires_at, created_at FROM local_connector_import_stagings WHERE user_id=$1 AND expires_at > $2",
		userID, now))
}

func (r *PostgresRepository) ClearImportStaging(ctx context.Context, userID string) error {
	_, err := locksession.Query(ctx, r.pool).Exec(ctx, "DELETE FROM local_connector_import_stagings WHERE user_id=$1", userID)
	return err
}
