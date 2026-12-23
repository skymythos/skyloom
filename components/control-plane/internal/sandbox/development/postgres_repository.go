package developmentenvironment

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/locksession"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

type postgresQuerier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

type PostgresRepository struct {
	query     postgresQuerier
	pool      *pgxpool.Pool
	lockSlots chan struct{}
}

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	slots := 8
	if pool != nil {
		slots = max(2, min(slots, int(pool.Config().MaxConns)))
	}
	return &PostgresRepository{query: pool, pool: pool, lockSlots: make(chan struct{}, slots)}
}

func (r *PostgresRepository) Migrate(ctx context.Context) error {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		return fmt.Errorf("read development environment migrations: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		migration, readErr := migrationFiles.ReadFile("migrations/" + entry.Name())
		if readErr != nil {
			return fmt.Errorf("read development environment migration %s: %w", entry.Name(), readErr)
		}
		if _, execErr := r.query.Exec(ctx, string(migration)); execErr != nil {
			return fmt.Errorf("apply development environment migration %s: %w", entry.Name(), execErr)
		}
	}
	return nil
}

const personalEnvironmentColumns = "id,user_id::text,handle,name,size,tier,image,image_template_id,operating_system,cpu_millis,memory_mib,cpu_limit_millis,memory_limit_mib,runtime_revision,template_ref,managed_services_json,agent_cli_plan_json,agent_cli_statuses_json,artifact_configuration_json,runtime_upgrade_json,resource_upgrade_json,resource_upgrade_receipt_json,pvc_name,pvc_uid,pvc_size_gib,storage_class_name,desired_state,observed_state,idle_timeout_seconds,last_activity_at,deleted_at,purge_after,revision,backup_status,legacy_migration_status,created_at,updated_at"

func scanPersonalEnvironment(row interface{ Scan(...any) error }) (PersonalEnvironment, error) {
	var value PersonalEnvironment
	if err := row.Scan(
		&value.ID,
		&value.UserID,
		&value.Handle,
		&value.Name,
		&value.Size,
		&value.Tier,
		&value.Image,
		&value.ImageTemplateID,
		&value.OperatingSystem,
		&value.CPUMillis,
		&value.MemoryMiB,
		&value.CPULimitMillis,
		&value.MemoryLimitMiB,
		&value.RuntimeRevision,
		&value.TemplateRef,
		&value.ManagedServicesJSON,
		&value.AgentCLIPlanJSON,
		&value.AgentCLIStatusesJSON,
		&value.ArtifactConfigurationJSON,
		&value.RuntimeUpgradeJSON,
		&value.ResourceUpgradeJSON,
		&value.ResourceUpgradeReceiptJSON,
		&value.WorkspaceReference,
		&value.WorkspaceIdentity,
		&value.WorkspaceSizeGiB,
		&value.StorageProfile,
		&value.DesiredState,
		&value.ObservedState,
		&value.IdleTimeoutSeconds,
		&value.LastActivityAt,
		&value.DeletedAt,
		&value.PurgeAfter,
		&value.Revision,
		&value.BackupStatus,
		&value.LegacyMigrationStatus,
		&value.CreatedAt,
		&value.UpdatedAt,
	); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return PersonalEnvironment{}, ErrPersonalEnvironmentNotFound
		}
		return PersonalEnvironment{}, err
	}
	return value, nil
}

func (r *PostgresRepository) CreatePersonalEnvironment(ctx context.Context, value PersonalEnvironment) (PersonalEnvironment, error) {
	if err := sandbox.CheckLifecycleOperation(ctx); err != nil {
		return PersonalEnvironment{}, err
	}
	if err := value.validateForCreate(); err != nil {
		return PersonalEnvironment{}, err
	}
	artifactConfigurationJSON := value.ArtifactConfigurationJSON
	if artifactConfigurationJSON == nil {
		artifactConfigurationJSON = json.RawMessage("null")
	}
	tier := sandboxsettings.NormalizeTier(value.Tier)
	saved, err := scanPersonalEnvironment(locksession.Query(ctx, r.query).QueryRow(ctx, "INSERT INTO user_personal_development_environments(id,user_id,handle,name,size,tier,image,image_template_id,operating_system,cpu_millis,memory_mib,cpu_limit_millis,memory_limit_mib,runtime_revision,template_ref,managed_services_json,agent_cli_plan_json,agent_cli_statuses_json,artifact_configuration_json,runtime_upgrade_json,pvc_name,pvc_uid,pvc_size_gib,storage_class_name,desired_state,observed_state,idle_timeout_seconds,last_activity_at,deleted_at,purge_after,revision,backup_status,legacy_migration_status,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$33,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,'null'::jsonb,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,1,$29,$30,$31,$32) ON CONFLICT DO NOTHING RETURNING "+personalEnvironmentColumns, value.ID, value.UserID, value.Handle, value.Name, value.Size, value.Image, value.ImageTemplateID, value.OperatingSystem, value.CPUMillis, value.MemoryMiB, value.CPULimitMillis, value.MemoryLimitMiB, value.RuntimeRevision, value.TemplateRef, value.ManagedServicesJSON, value.AgentCLIPlanJSON, value.AgentCLIStatusesJSON, artifactConfigurationJSON, value.WorkspaceReference, value.WorkspaceIdentity, value.WorkspaceSizeGiB, value.StorageProfile, value.DesiredState, value.ObservedState, value.IdleTimeoutSeconds, value.LastActivityAt, value.DeletedAt, value.PurgeAfter, value.BackupStatus, value.LegacyMigrationStatus, value.CreatedAt, value.UpdatedAt, tier))
	if errors.Is(err, ErrPersonalEnvironmentNotFound) {
		return PersonalEnvironment{}, ErrPersonalEnvironmentExists
	}
	return saved, err
}

func (r *PostgresRepository) GetPersonalEnvironment(ctx context.Context, userID string) (PersonalEnvironment, error) {
	return scanPersonalEnvironment(locksession.Query(ctx, r.query).QueryRow(ctx, "SELECT "+personalEnvironmentColumns+" FROM user_personal_development_environments WHERE user_id=$1", userID))
}

func (r *PostgresRepository) ListPersonalEnvironments(ctx context.Context) ([]PersonalEnvironment, error) {
	rows, err := locksession.Query(ctx, r.query).Query(ctx, "SELECT "+personalEnvironmentColumns+" FROM user_personal_development_environments ORDER BY user_id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := make([]PersonalEnvironment, 0)
	for rows.Next() {
		value, scanErr := scanPersonalEnvironment(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

func (r *PostgresRepository) SavePersonalEnvironment(ctx context.Context, value PersonalEnvironment, expected uint64) (PersonalEnvironment, error) {
	if err := sandbox.CheckLifecycleOperation(ctx); err != nil {
		return PersonalEnvironment{}, err
	}
	if err := value.validateForSave(); err != nil {
		return PersonalEnvironment{}, err
	}
	if expected == 0 {
		return PersonalEnvironment{}, ErrPersonalEnvironmentRevisionConflict
	}
	if value.RuntimeUpgradeJSON == nil {
		value.RuntimeUpgradeJSON = json.RawMessage("null")
	}
	if value.ResourceUpgradeJSON == nil {
		value.ResourceUpgradeJSON = json.RawMessage("null")
	}
	saved, err := scanPersonalEnvironment(locksession.Query(ctx, r.query).QueryRow(ctx, "UPDATE user_personal_development_environments SET resource_upgrade_json=$14,runtime_upgrade_json=$3,desired_state=$4,observed_state=$5,idle_timeout_seconds=$6,last_activity_at=$7,deleted_at=$8,purge_after=$9,revision=revision+1,backup_status=$10,legacy_migration_status=$11,updated_at=$12 WHERE id=$1 AND user_id=$2 AND revision=$13 RETURNING "+personalEnvironmentColumns, value.ID, value.UserID, value.RuntimeUpgradeJSON, value.DesiredState, value.ObservedState, value.IdleTimeoutSeconds, value.LastActivityAt, value.DeletedAt, value.PurgeAfter, value.BackupStatus, value.LegacyMigrationStatus, value.UpdatedAt, expected, value.ResourceUpgradeJSON))
	if !errors.Is(err, ErrPersonalEnvironmentNotFound) {
		return saved, err
	}
	if _, getErr := r.GetPersonalEnvironment(ctx, value.UserID); errors.Is(getErr, ErrPersonalEnvironmentNotFound) {
		return PersonalEnvironment{}, ErrPersonalEnvironmentNotFound
	} else if getErr != nil {
		return PersonalEnvironment{}, getErr
	}
	return PersonalEnvironment{}, ErrPersonalEnvironmentRevisionConflict
}

func (r *PostgresRepository) SavePersonalEnvironmentRuntimeUpgrade(ctx context.Context, value PersonalEnvironment, expected uint64) (PersonalEnvironment, error) {
	if err := sandbox.CheckLifecycleOperation(ctx); err != nil {
		return PersonalEnvironment{}, err
	}
	if err := value.validateForSave(); err != nil {
		return PersonalEnvironment{}, err
	}
	if value.RuntimeUpgradeJSON == nil {
		value.RuntimeUpgradeJSON = json.RawMessage("null")
	}
	saved, err := scanPersonalEnvironment(locksession.Query(ctx, r.query).QueryRow(ctx, "UPDATE user_personal_development_environments SET image=$3,runtime_revision=$4,template_ref=$5,runtime_upgrade_json=$6,desired_state=$7,observed_state=$8,last_activity_at=$9,revision=revision+1,updated_at=$10 WHERE id=$1 AND user_id=$2 AND revision=$11 RETURNING "+personalEnvironmentColumns, value.ID, value.UserID, value.Image, value.RuntimeRevision, value.TemplateRef, value.RuntimeUpgradeJSON, value.DesiredState, value.ObservedState, value.LastActivityAt, value.UpdatedAt, expected))
	if errors.Is(err, ErrPersonalEnvironmentNotFound) {
		return PersonalEnvironment{}, ErrPersonalEnvironmentRevisionConflict
	}
	return saved, err
}

// PurgePersonalEnvironment only removes a soft-deleted record. The caller is
// responsible for completing the PVC's physical deletion before invoking it.
func (r *PostgresRepository) PurgePersonalEnvironment(ctx context.Context, userID, id string, expected uint64) error {
	if err := sandbox.CheckLifecycleOperation(ctx); err != nil {
		return err
	}
	if userID == "" || id == "" || expected == 0 {
		return ErrPersonalEnvironmentInvalid
	}
	tag, err := locksession.Query(ctx, r.query).Exec(ctx, "DELETE FROM user_personal_development_environments WHERE user_id=$1 AND id=$2 AND revision=$3 AND deleted_at IS NOT NULL", userID, id, expected)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	if _, getErr := r.GetPersonalEnvironment(ctx, userID); errors.Is(getErr, ErrPersonalEnvironmentNotFound) {
		return ErrPersonalEnvironmentNotFound
	} else if getErr != nil {
		return getErr
	}
	return ErrPersonalEnvironmentRevisionConflict
}

var _ PersonalEnvironmentRepository = (*PostgresRepository)(nil)
