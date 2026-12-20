package sandboxcatalog

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/locksession"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_sandbox_catalog.sql
var migration string

//go:embed migrations/002_instance_budget_and_reservations.sql
var migrationBudget string

//go:embed migrations/003_instance_name_and_connection.sql
var migrationIdentity string

//go:embed migrations/004_provider_protocol_label.sql
var migrationProtocolLabel string

//go:embed migrations/005_reservation_revision.sql
var migrationReservationRevision string

//go:embed migrations/006_instance_e2b_config.sql
var migrationE2BConfig string

type pgQuerier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

type PostgresRepository struct{ query pgQuerier }

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{query: pool}
}
func (r *PostgresRepository) Migrate(ctx context.Context) error {
	if _, err := r.query.Exec(ctx, migration); err != nil {
		return err
	}
	if _, err := r.query.Exec(ctx, migrationBudget); err != nil {
		return err
	}
	if _, err := r.query.Exec(ctx, migrationIdentity); err != nil {
		return err
	}
	if _, err := r.query.Exec(ctx, migrationProtocolLabel); err != nil {
		return err
	}
	if _, err := r.query.Exec(ctx, migrationReservationRevision); err != nil {
		return err
	}
	_, err := r.query.Exec(ctx, migrationE2BConfig)
	return err
}

func jsonValue(value any) ([]byte, error)   { return json.Marshal(value) }
func decode(value []byte, target any) error { return json.Unmarshal(value, target) }
func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

const definitionColumns = "id,name,protocol_versions,features,artifact_kinds,platforms,revision,updated_by,updated_at"

func scanDefinition(row interface{ Scan(...any) error }) (ProviderDefinition, error) {
	var v ProviderDefinition
	var protocols, features, kinds, platforms []byte
	if err := row.Scan(&v.ID, &v.Name, &protocols, &features, &kinds, &platforms, &v.Revision, &v.UpdatedBy, &v.UpdatedAt); err != nil {
		return ProviderDefinition{}, notFound(err)
	}
	if err := decode(protocols, &v.ProtocolVersions); err != nil {
		return ProviderDefinition{}, err
	}
	if err := decode(features, &v.Features); err != nil {
		return ProviderDefinition{}, err
	}
	if err := decode(kinds, &v.ArtifactKinds); err != nil {
		return ProviderDefinition{}, err
	}
	if err := decode(platforms, &v.Platforms); err != nil {
		return ProviderDefinition{}, err
	}
	return v, nil
}
func (r *PostgresRepository) GetDefinition(ctx context.Context, id string) (ProviderDefinition, error) {
	return scanDefinition(r.query.QueryRow(ctx, "SELECT "+definitionColumns+" FROM sandbox_provider_definitions WHERE id=$1", id))
}
func (r *PostgresRepository) ListDefinitions(ctx context.Context) ([]ProviderDefinition, error) {
	rows, err := r.query.Query(ctx, "SELECT "+definitionColumns+" FROM sandbox_provider_definitions ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var values []ProviderDefinition
	for rows.Next() {
		v, scanErr := scanDefinition(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, v)
	}
	return values, rows.Err()
}
func (r *PostgresRepository) SaveDefinition(ctx context.Context, v ProviderDefinition, expected uint64) (ProviderDefinition, error) {
	p, err := jsonValue(v.ProtocolVersions)
	if err != nil {
		return ProviderDefinition{}, err
	}
	f, err := jsonValue(v.Features)
	if err != nil {
		return ProviderDefinition{}, err
	}
	k, err := jsonValue(v.ArtifactKinds)
	if err != nil {
		return ProviderDefinition{}, err
	}
	platforms, err := jsonValue(v.Platforms)
	if err != nil {
		return ProviderDefinition{}, err
	}
	var row pgx.Row
	if expected == 0 {
		row = r.query.QueryRow(ctx, "INSERT INTO sandbox_provider_definitions(id,name,protocol_versions,features,artifact_kinds,platforms,revision,updated_by,updated_at) VALUES($1,$2,$3,$4,$5,$6,1,$7,$8) ON CONFLICT DO NOTHING RETURNING "+definitionColumns, v.ID, v.Name, p, f, k, platforms, v.UpdatedBy, v.UpdatedAt)
	} else {
		row = r.query.QueryRow(ctx, "UPDATE sandbox_provider_definitions SET name=$2,protocol_versions=$3,features=$4,artifact_kinds=$5,platforms=$6,revision=revision+1,updated_by=$7,updated_at=$8 WHERE id=$1 AND revision=$9 RETURNING "+definitionColumns, v.ID, v.Name, p, f, k, platforms, v.UpdatedBy, v.UpdatedAt, expected)
	}
	saved, err := scanDefinition(row)
	if errors.Is(err, ErrNotFound) {
		return ProviderDefinition{}, ErrRevisionConflict
	}
	return saved, err
}

const instanceColumns = "id,provider_id,endpoint,region,credential_ref,protocol_versions,features,artifact_kinds,platforms,runner_access_modes,state,capacity,retry_after_seconds,cpu_budget_millis,memory_budget_mib,connection_token_ciphertext,display_name,connection_status,revision,updated_by,updated_at,e2b_config"

func scanInstance(row interface{ Scan(...any) error }) (ProviderInstance, error) {
	var v ProviderInstance
	var p, f, k, platforms, modes, e2bRaw []byte
	if err := row.Scan(&v.ID, &v.ProviderID, &v.Endpoint, &v.Region, &v.CredentialRef, &p, &f, &k, &platforms, &modes, &v.State, &v.Capacity, &v.RetryAfterSeconds, &v.CPUBudgetMillis, &v.MemoryBudgetMiB, &v.ConnectionTokenCipher, &v.Name, &v.ConnectionStatus, &v.Revision, &v.UpdatedBy, &v.UpdatedAt, &e2bRaw); err != nil {
		return ProviderInstance{}, notFound(err)
	}
	for _, item := range []struct {
		raw    []byte
		target any
	}{{p, &v.ProtocolVersions}, {f, &v.Features}, {k, &v.ArtifactKinds}, {platforms, &v.Platforms}, {modes, &v.RunnerAccessModes}} {
		if err := decode(item.raw, item.target); err != nil {
			return ProviderInstance{}, err
		}
	}
	if len(e2bRaw) > 0 {
		var cfg E2BClusterConfig
		if err := decode(e2bRaw, &cfg); err != nil {
			return ProviderInstance{}, err
		}
		v.E2BConfig = canonicalE2BConfig(&cfg)
	}
	return v, nil
}
func (r *PostgresRepository) GetInstance(ctx context.Context, id string) (ProviderInstance, error) {
	return scanInstance(r.query.QueryRow(ctx, "SELECT "+instanceColumns+" FROM sandbox_provider_instances WHERE id=$1", id))
}
func (r *PostgresRepository) ListInstances(ctx context.Context) ([]ProviderInstance, error) {
	rows, err := r.query.Query(ctx, "SELECT "+instanceColumns+" FROM sandbox_provider_instances ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var values []ProviderInstance
	for rows.Next() {
		v, e := scanInstance(rows)
		if e != nil {
			return nil, e
		}
		values = append(values, v)
	}
	return values, rows.Err()
}
func (r *PostgresRepository) SaveInstance(ctx context.Context, v ProviderInstance, expected uint64) (ProviderInstance, error) {
	p, _ := jsonValue(v.ProtocolVersions)
	f, _ := jsonValue(v.Features)
	k, _ := jsonValue(v.ArtifactKinds)
	platforms, _ := jsonValue(v.Platforms)
	modes, _ := jsonValue(v.RunnerAccessModes)
	e2bCfg := []byte("{}")
	if v.E2BConfig != nil {
		encoded, err := jsonValue(v.E2BConfig)
		if err != nil {
			return ProviderInstance{}, err
		}
		e2bCfg = encoded
	}
	if !validConnectionStatus(v.ConnectionStatus) {
		v.ConnectionStatus = ConnectionUnknown
	}
	var row pgx.Row
	if expected == 0 {
		row = r.query.QueryRow(ctx, "INSERT INTO sandbox_provider_instances(id,provider_id,endpoint,region,credential_ref,protocol_versions,features,artifact_kinds,platforms,runner_access_modes,state,capacity,retry_after_seconds,cpu_budget_millis,memory_budget_mib,connection_token_ciphertext,display_name,connection_status,revision,updated_by,updated_at,e2b_config) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,1,$19,$20,$21) ON CONFLICT DO NOTHING RETURNING "+instanceColumns, v.ID, v.ProviderID, v.Endpoint, v.Region, v.CredentialRef, p, f, k, platforms, modes, v.State, v.Capacity, v.RetryAfterSeconds, v.CPUBudgetMillis, v.MemoryBudgetMiB, v.ConnectionTokenCipher, v.Name, v.ConnectionStatus, v.UpdatedBy, v.UpdatedAt, e2bCfg)
	} else {
		row = r.query.QueryRow(ctx, "UPDATE sandbox_provider_instances SET provider_id=$2,endpoint=$3,region=$4,credential_ref=$5,protocol_versions=$6,features=$7,artifact_kinds=$8,platforms=$9,runner_access_modes=$10,state=$11,capacity=$12,retry_after_seconds=$13,cpu_budget_millis=$14,memory_budget_mib=$15,connection_token_ciphertext=$16,display_name=$17,connection_status=$18,revision=revision+1,updated_by=$19,updated_at=$20,e2b_config=$21 WHERE id=$1 AND revision=$22 RETURNING "+instanceColumns, v.ID, v.ProviderID, v.Endpoint, v.Region, v.CredentialRef, p, f, k, platforms, modes, v.State, v.Capacity, v.RetryAfterSeconds, v.CPUBudgetMillis, v.MemoryBudgetMiB, v.ConnectionTokenCipher, v.Name, v.ConnectionStatus, v.UpdatedBy, v.UpdatedAt, e2bCfg, expected)
	}
	saved, err := scanInstance(row)
	if errors.Is(err, ErrNotFound) {
		return ProviderInstance{}, ErrRevisionConflict
	}
	return saved, err
}

const templateColumns = "id,version,provider_id,artifact,platforms,required_features,published_by,published_at"

func scanTemplate(row interface{ Scan(...any) error }) (TemplateRelease, error) {
	var v TemplateRelease
	var artifact, platforms, features []byte
	if err := row.Scan(&v.ID, &v.Version, &v.ProviderID, &artifact, &platforms, &features, &v.PublishedBy, &v.PublishedAt); err != nil {
		return TemplateRelease{}, notFound(err)
	}
	if err := decode(artifact, &v.Artifact); err != nil {
		return TemplateRelease{}, err
	}
	if err := decode(platforms, &v.Platforms); err != nil {
		return TemplateRelease{}, err
	}
	if err := decode(features, &v.RequiredFeatures); err != nil {
		return TemplateRelease{}, err
	}
	return v, nil
}
func (r *PostgresRepository) GetTemplate(ctx context.Context, ref TemplateRef) (TemplateRelease, error) {
	return scanTemplate(r.query.QueryRow(ctx, "SELECT "+templateColumns+" FROM sandbox_template_releases WHERE id=$1 AND version=$2", ref.ID, ref.Version))
}
func (r *PostgresRepository) PublishTemplate(ctx context.Context, v TemplateRelease) (TemplateRelease, error) {
	a, _ := jsonValue(v.Artifact)
	p, _ := jsonValue(v.Platforms)
	f, _ := jsonValue(v.RequiredFeatures)
	saved, err := scanTemplate(r.query.QueryRow(ctx, "INSERT INTO sandbox_template_releases(id,version,provider_id,artifact,platforms,required_features,published_by,published_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING RETURNING "+templateColumns, v.ID, v.Version, v.ProviderID, a, p, f, v.PublishedBy, v.PublishedAt))
	if errors.Is(err, ErrNotFound) {
		return TemplateRelease{}, ErrReleaseExists
	}
	return saved, err
}

const policyColumns = "workspace_id,allowed_instances,allowed_templates,default_instance_id,default_template,required_features,revision,updated_by,updated_at"

func scanPolicy(row interface{ Scan(...any) error }) (WorkspacePolicy, error) {
	var v WorkspacePolicy
	var instances, templates, defaultTemplate, features []byte
	if err := row.Scan(&v.WorkspaceID, &instances, &templates, &v.DefaultInstanceID, &defaultTemplate, &features, &v.Revision, &v.UpdatedBy, &v.UpdatedAt); err != nil {
		return WorkspacePolicy{}, notFound(err)
	}
	for _, item := range []struct {
		raw    []byte
		target any
	}{{instances, &v.AllowedInstances}, {templates, &v.AllowedTemplates}, {defaultTemplate, &v.DefaultTemplate}, {features, &v.RequiredFeatures}} {
		if err := decode(item.raw, item.target); err != nil {
			return WorkspacePolicy{}, err
		}
	}
	return v, nil
}
func (r *PostgresRepository) GetPolicy(ctx context.Context, workspaceID string) (WorkspacePolicy, error) {
	return scanPolicy(r.query.QueryRow(ctx, "SELECT "+policyColumns+" FROM workspace_sandbox_policies WHERE workspace_id=$1", workspaceID))
}
func (r *PostgresRepository) SavePolicy(ctx context.Context, v WorkspacePolicy, expected uint64) (WorkspacePolicy, error) {
	instances, _ := jsonValue(v.AllowedInstances)
	templates, _ := jsonValue(v.AllowedTemplates)
	def, _ := jsonValue(v.DefaultTemplate)
	features, _ := jsonValue(v.RequiredFeatures)
	var row pgx.Row
	if expected == 0 {
		row = r.query.QueryRow(ctx, "INSERT INTO workspace_sandbox_policies(workspace_id,allowed_instances,allowed_templates,default_instance_id,default_template,required_features,revision,updated_by,updated_at) VALUES($1,$2,$3,$4,$5,$6,1,$7,$8) ON CONFLICT DO NOTHING RETURNING "+policyColumns, v.WorkspaceID, instances, templates, v.DefaultInstanceID, def, features, v.UpdatedBy, v.UpdatedAt)
	} else {
		row = r.query.QueryRow(ctx, "UPDATE workspace_sandbox_policies SET allowed_instances=$2,allowed_templates=$3,default_instance_id=$4,default_template=$5,required_features=$6,revision=revision+1,updated_by=$7,updated_at=$8 WHERE workspace_id=$1 AND revision=$9 RETURNING "+policyColumns, v.WorkspaceID, instances, templates, v.DefaultInstanceID, def, features, v.UpdatedBy, v.UpdatedAt, expected)
	}
	saved, err := scanPolicy(row)
	if errors.Is(err, ErrNotFound) {
		return WorkspacePolicy{}, ErrRevisionConflict
	}
	return saved, err
}

func (r *PostgresRepository) UpsertReservation(ctx context.Context, value ResourceReservation) error {
	if err := sandbox.CheckLifecycleOperation(ctx); err != nil {
		return err
	}
	_, err := locksession.Query(ctx, r.query).Exec(ctx, "INSERT INTO sandbox_resource_reservations(provider_instance_id,identity,cpu_millis,memory_mib,released,updated_at) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT (provider_instance_id, identity) DO UPDATE SET cpu_millis=EXCLUDED.cpu_millis, memory_mib=EXCLUDED.memory_mib, released=EXCLUDED.released, updated_at=EXCLUDED.updated_at, revision=sandbox_resource_reservations.revision+1", value.ProviderInstanceID, value.Identity, value.CPUMillis, value.MemoryMiB, value.Released, value.UpdatedAt)
	return err
}

func (r *PostgresRepository) SetConnectionStatuses(ctx context.Context, mountedIDs []string) error {
	if mountedIDs == nil {
		mountedIDs = []string{}
	}
	_, err := r.query.Exec(ctx, "UPDATE sandbox_provider_instances SET connection_status = CASE WHEN id = ANY($1::text[]) THEN 'mounted' ELSE 'registered' END", mountedIDs)
	return err
}

func (r *PostgresRepository) ListReservations(ctx context.Context) ([]ResourceReservation, error) {
	rows, err := locksession.Query(ctx, r.query).Query(ctx, "SELECT provider_instance_id,identity,cpu_millis,memory_mib,released,updated_at,revision FROM sandbox_resource_reservations ORDER BY provider_instance_id, identity")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var values []ResourceReservation
	for rows.Next() {
		var value ResourceReservation
		if err = rows.Scan(&value.ProviderInstanceID, &value.Identity, &value.CPUMillis, &value.MemoryMiB, &value.Released, &value.UpdatedAt, &value.Revision); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

var _ Repository = (*PostgresRepository)(nil)
