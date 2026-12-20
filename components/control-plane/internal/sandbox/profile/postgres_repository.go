package environmentconfig

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_environment_config.sql
var migration string

//go:embed migrations/002_default_environment.sql
var defaultEnvironmentMigration string

//go:embed migrations/003_value_user_scope.sql
var valueUserScopeMigration string

//go:embed migrations/004_environment_capabilities.sql
var environmentCapabilitiesMigration string

//go:embed migrations/005_environment_workspace.sql
var environmentWorkspaceMigration string

//go:embed migrations/006_personal_environment.sql
var personalEnvironmentMigration string

//go:embed migrations/007_environment_runtime_image.sql
var environmentRuntimeImageMigration string

type PostgresRepository struct{ pool *pgxpool.Pool }

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, ErrInvalid
	}
	return &PostgresRepository{pool}, nil
}
func (r *PostgresRepository) Migrate(c context.Context) error {
	if r == nil || r.pool == nil {
		return ErrInvalid
	}
	if _, e := r.pool.Exec(c, migration+"\n"+defaultEnvironmentMigration+"\n"+valueUserScopeMigration+"\n"+environmentCapabilitiesMigration+"\n"+environmentWorkspaceMigration+"\n"+personalEnvironmentMigration+"\n"+environmentRuntimeImageMigration); e != nil {
		return e
	}
	return r.migrateCapabilityRefs(c)
}
func no(e error) error {
	if errors.Is(e, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return e
}
func insertError(err, conflict error) error {
	var postgresError *pgconn.PgError
	if errors.As(err, &postgresError) && postgresError.Code == "23505" {
		return conflict
	}
	return err
}
func ar(a ArtifactRef) []any { return []any{string(a.Kind), a.ID, a.Version, a.WorkspaceID} }

const environmentColumns = `id,capabilities_configured,owner_user_id,workspace_id,name,description,instructions,runtime_image_id,capabilities,revision,created_by,updated_by,created_at,updated_at`

func encodeCapabilities(v []Capability) ([]byte, error) {
	if len(v) == 0 {
		return []byte("[]"), nil
	}
	return json.Marshal(v)
}
func scanEnvironment(row pgx.Row) (v Environment, e error) {
	var capabilities []byte
	if e = row.Scan(&v.ID, &v.CapabilitiesConfigured, &v.OwnerUserID, &v.WorkspaceID, &v.Name, &v.Description, &v.Instructions, &v.RuntimeImageID, &capabilities, &v.Revision, &v.CreatedBy, &v.UpdatedBy, &v.CreatedAt, &v.UpdatedAt); e != nil {
		return
	}
	if len(capabilities) > 0 {
		e = json.Unmarshal(capabilities, &v.Capabilities)
	}
	if len(v.Capabilities) == 0 {
		v.Capabilities = nil
	}
	return
}
func (r *PostgresRepository) ListEnvironments(c context.Context) ([]Environment, error) {
	return r.queryEnvironments(c, `SELECT `+environmentColumns+` FROM environment_config_environments ORDER BY name`)
}

// ListEnvironmentsForWorkspace 只读取一个工作区的环境和平台级（workspace_id 为空）环境，顺序与 ListEnvironments 一致。
func (r *PostgresRepository) ListEnvironmentsForWorkspace(c context.Context, workspaceID string) ([]Environment, error) {
	return r.queryEnvironments(c, `SELECT `+environmentColumns+` FROM environment_config_environments WHERE owner_user_id='' AND (workspace_id=$1 OR workspace_id='') ORDER BY name`, workspaceID)
}

func (r *PostgresRepository) queryEnvironments(c context.Context, query string, args ...any) ([]Environment, error) {
	rows, err := r.pool.Query(c, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Environment{}
	for rows.Next() {
		v, err := scanEnvironment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (r *PostgresRepository) GetEnvironment(c context.Context, id string) (Environment, error) {
	v, e := scanEnvironment(r.pool.QueryRow(c, `SELECT `+environmentColumns+` FROM environment_config_environments WHERE id=$1`, id))
	return v, no(e)
}
func (r *PostgresRepository) SaveEnvironment(c context.Context, v Environment, x uint64) (Environment, error) {
	capabilities, e := encodeCapabilities(v.Capabilities)
	if e != nil {
		return Environment{}, e
	}
	q := `UPDATE environment_config_environments SET workspace_id=$2,name=$3,description=$4,instructions=$5,runtime_image_id=$6,capabilities=$7,revision=$8,updated_by=$9,updated_at=$10,owner_user_id=$12,capabilities_configured=$13 WHERE id=$1 AND revision=$11`
	tag, e := r.pool.Exec(c, q, v.ID, v.WorkspaceID, v.Name, v.Description, v.Instructions, v.RuntimeImageID, capabilities, v.Revision, v.UpdatedBy, v.UpdatedAt, x, v.OwnerUserID, v.CapabilitiesConfigured)
	if e == nil && tag.RowsAffected() == 1 {
		return v, nil
	}
	if e != nil {
		return Environment{}, e
	}
	if x != 0 {
		return Environment{}, ErrRevisionConflict
	}
	_, e = r.pool.Exec(c, `INSERT INTO environment_config_environments (`+environmentColumns+`) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`, v.ID, v.CapabilitiesConfigured, v.OwnerUserID, v.WorkspaceID, v.Name, v.Description, v.Instructions, v.RuntimeImageID, capabilities, v.Revision, v.CreatedBy, v.UpdatedBy, v.CreatedAt, v.UpdatedAt)
	if e != nil {
		return Environment{}, insertError(e, ErrRevisionConflict)
	}
	return v, nil
}

// DeleteEnvironment removes one Environment together with its stored values.
// Snapshots keep their frozen copies so historical Runs stay reproducible.
func (r *PostgresRepository) DeleteEnvironment(c context.Context, id string, x uint64) error {
	tx, e := r.pool.Begin(c)
	if e != nil {
		return e
	}
	defer func() { _ = tx.Rollback(c) }()
	var revision uint64
	if e = tx.QueryRow(c, `SELECT revision FROM environment_config_environments WHERE id=$1 FOR UPDATE`, id).Scan(&revision); e != nil {
		return no(e)
	}
	if revision != x {
		return ErrRevisionConflict
	}
	if _, e = tx.Exec(c, `DELETE FROM environment_config_values WHERE environment_id=$1`, id); e != nil {
		return e
	}
	if _, e = tx.Exec(c, `DELETE FROM environment_config_environments WHERE id=$1 AND revision=$2`, id, x); e != nil {
		return e
	}
	return tx.Commit(c)
}
func scanValue(row pgx.Row) (v SecretValue, e error) {
	e = row.Scan(&v.EnvironmentID, &v.UserID, &v.ArtifactKind, &v.ArtifactID, &v.Key, &v.Ciphertext, &v.KeyVersion, &v.Revision, &v.UpdatedBy, &v.UpdatedAt)
	return
}
func (r *PostgresRepository) ListValues(c context.Context, e, u string, k ArtifactKind, a string) (out []SecretValue, err error) {
	out = []SecretValue{}
	rows, err := r.pool.Query(c, `SELECT environment_id,user_id,artifact_kind,artifact_id,key,ciphertext,key_version,revision,updated_by,updated_at FROM environment_config_values WHERE environment_id=$1 AND user_id=$2 AND artifact_kind=$3 AND artifact_id=$4 ORDER BY key`, e, u, string(k), a)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		v, x := scanValue(rows)
		if x != nil {
			return nil, x
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (r *PostgresRepository) ListPlatformValuesIn(c context.Context, environmentIDs []string) ([]SecretValue, error) {
	rows, err := r.pool.Query(c, `SELECT environment_id,user_id,artifact_kind,artifact_id,key,ciphertext,key_version,revision,updated_by,updated_at FROM environment_config_values WHERE environment_id=ANY($1) AND user_id='' AND artifact_kind='' AND artifact_id='' ORDER BY environment_id,key`, environmentIDs)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (SecretValue, error) { return scanValue(row) })
}
func (r *PostgresRepository) LoadValues(c context.Context, e, u string, a ArtifactRef, p, o []string) ([]SecretValue, []string, error) {
	tx, x := r.pool.BeginTx(c, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if x != nil {
		return nil, nil, x
	}
	defer tx.Rollback(c)
	var present int
	if x = tx.QueryRow(c, `SELECT 1 FROM environment_config_environments WHERE id=$1`, e).Scan(&present); x != nil {
		return nil, nil, no(x)
	}
	out := []SecretValue{}
	missing := []string{}
	for _, s := range []struct {
		k        ArtifactKind
		id, p, u string
		keys     []string
	}{{"", "", "platform.", "", p}, {a.Kind, a.ID, "artifact.", u, o}} {
		for _, key := range s.keys {
			v, x := scanValue(tx.QueryRow(c, `SELECT environment_id,user_id,artifact_kind,artifact_id,key,ciphertext,key_version,revision,updated_by,updated_at FROM environment_config_values WHERE environment_id=$1 AND user_id=$2 AND artifact_kind=$3 AND artifact_id=$4 AND key=$5`, e, s.u, string(s.k), s.id, key))
			if errors.Is(x, pgx.ErrNoRows) {
				missing = append(missing, s.p+key)
			} else if x != nil {
				return nil, nil, x
			} else {
				out = append(out, v)
			}
		}
	}
	sort.Strings(missing)
	return out, missing, tx.Commit(c)
}
func (r *PostgresRepository) GetValue(c context.Context, e, u string, k ArtifactKind, a, key string) (v SecretValue, x error) {
	v, x = scanValue(r.pool.QueryRow(c, `SELECT environment_id,user_id,artifact_kind,artifact_id,key,ciphertext,key_version,revision,updated_by,updated_at FROM environment_config_values WHERE environment_id=$1 AND user_id=$2 AND artifact_kind=$3 AND artifact_id=$4 AND key=$5`, e, u, string(k), a, key))
	return v, no(x)
}
func (r *PostgresRepository) SaveValue(c context.Context, v SecretValue, x uint64) (SecretValue, error) {
	tag, e := r.pool.Exec(c, `UPDATE environment_config_values SET ciphertext=$6,key_version=$7,revision=$8,updated_by=$9,updated_at=$10 WHERE environment_id=$1 AND user_id=$2 AND artifact_kind=$3 AND artifact_id=$4 AND key=$5 AND revision=$11`, v.EnvironmentID, v.UserID, string(v.ArtifactKind), v.ArtifactID, v.Key, v.Ciphertext, v.KeyVersion, v.Revision, v.UpdatedBy, v.UpdatedAt, x)
	if e == nil && tag.RowsAffected() == 1 {
		return v, nil
	}
	if e != nil {
		return SecretValue{}, e
	}
	if x != 0 {
		return SecretValue{}, ErrRevisionConflict
	}
	_, e = r.pool.Exec(c, `INSERT INTO environment_config_values(environment_id,user_id,artifact_kind,artifact_id,key,ciphertext,key_version,revision,updated_by,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, v.EnvironmentID, v.UserID, string(v.ArtifactKind), v.ArtifactID, v.Key, v.Ciphertext, v.KeyVersion, v.Revision, v.UpdatedBy, v.UpdatedAt)
	if e != nil {
		return SecretValue{}, insertError(e, ErrRevisionConflict)
	}
	return v, nil
}
func arrays(p, o []string) ([]byte, []byte) {
	a, _ := json.Marshal(p)
	b, _ := json.Marshal(o)
	return a, b
}
func scanTemplate(row pgx.Row) (v Template, e error) {
	var p, o []byte
	e = row.Scan(&v.Artifact.Kind, &v.Artifact.ID, &v.Artifact.Version, &v.Artifact.WorkspaceID, &v.Content, &p, &o, &v.Revision, &v.UpdatedBy, &v.UpdatedAt)
	if e != nil {
		return
	}
	if e = json.Unmarshal(p, &v.PlatformKeys); e != nil {
		return
	}
	e = json.Unmarshal(o, &v.OwnKeys)
	return
}
func (r *PostgresRepository) GetTemplate(c context.Context, a ArtifactRef) (v Template, e error) {
	v, e = scanTemplate(r.pool.QueryRow(c, `SELECT artifact_kind,artifact_id,artifact_version,workspace_id,content,platform_keys,own_keys,revision,updated_by,updated_at FROM environment_config_templates WHERE artifact_kind=$1 AND artifact_id=$2 AND artifact_version=$3 AND workspace_id=$4`, ar(a)...))
	return v, no(e)
}
func (r *PostgresRepository) SaveTemplate(c context.Context, v Template, x uint64) (Template, error) {
	p, o := arrays(v.PlatformKeys, v.OwnKeys)
	tag, e := r.pool.Exec(c, `UPDATE environment_config_templates SET content=$5,platform_keys=$6,own_keys=$7,revision=$8,updated_by=$9,updated_at=$10 WHERE artifact_kind=$1 AND artifact_id=$2 AND artifact_version=$3 AND workspace_id=$4 AND revision=$11`, v.Artifact.Kind, v.Artifact.ID, v.Artifact.Version, v.Artifact.WorkspaceID, v.Content, p, o, v.Revision, v.UpdatedBy, v.UpdatedAt, x)
	if e == nil && tag.RowsAffected() == 1 {
		return v, nil
	}
	if e != nil {
		return Template{}, e
	}
	if x != 0 {
		return Template{}, ErrRevisionConflict
	}
	_, e = r.pool.Exec(c, `INSERT INTO environment_config_templates VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, v.Artifact.Kind, v.Artifact.ID, v.Artifact.Version, v.Artifact.WorkspaceID, v.Content, p, o, v.Revision, v.UpdatedBy, v.UpdatedAt)
	if e != nil {
		return Template{}, insertError(e, ErrRevisionConflict)
	}
	return v, nil
}
func scanRelease(row pgx.Row) (v Release, e error) {
	var p, o []byte
	e = row.Scan(&v.Artifact.Kind, &v.Artifact.ID, &v.Artifact.Version, &v.Artifact.WorkspaceID, &v.Version, &v.Content, &p, &o, &v.Digest, &v.PublishedBy, &v.PublishedAt)
	if e != nil {
		return
	}
	if e = json.Unmarshal(p, &v.PlatformKeys); e != nil {
		return
	}
	e = json.Unmarshal(o, &v.OwnKeys)
	return
}
func (r *PostgresRepository) GetRelease(c context.Context, a ArtifactRef, ver string) (v Release, e error) {
	v, e = scanRelease(r.pool.QueryRow(c, `SELECT artifact_kind,artifact_id,artifact_version,workspace_id,version,content,platform_keys,own_keys,digest,published_by,published_at FROM environment_config_releases WHERE artifact_kind=$1 AND artifact_id=$2 AND artifact_version=$3 AND workspace_id=$4 AND version=$5`, append(ar(a), ver)...))
	return v, no(e)
}
func (r *PostgresRepository) ListReleases(c context.Context, a ArtifactRef) (out []Release, e error) {
	out = []Release{}
	rows, e := r.pool.Query(c, `SELECT artifact_kind,artifact_id,artifact_version,workspace_id,version,content,platform_keys,own_keys,digest,published_by,published_at FROM environment_config_releases WHERE artifact_kind=$1 AND artifact_id=$2 AND artifact_version=$3 AND workspace_id=$4 ORDER BY published_at DESC`, ar(a)...)
	if e != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		v, x := scanRelease(rows)
		if x != nil {
			return nil, x
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (r *PostgresRepository) SaveRelease(c context.Context, v Release) (Release, error) {
	p, o := arrays(v.PlatformKeys, v.OwnKeys)
	_, e := r.pool.Exec(c, `INSERT INTO environment_config_releases VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, v.Artifact.Kind, v.Artifact.ID, v.Artifact.Version, v.Artifact.WorkspaceID, v.Version, v.Content, p, o, v.Digest, v.PublishedBy, v.PublishedAt)
	if e != nil {
		return Release{}, insertError(e, ErrVersionExists)
	}
	return v, nil
}
func (r *PostgresRepository) GetSnapshotByUseID(c context.Context, by, use string) (v UseSnapshot, e error) {
	e = r.pool.QueryRow(c, `SELECT id,use_id,artifact_kind,artifact_id,artifact_version,workspace_id,template_version,environment_id,digest,created_by,created_at FROM environment_config_snapshots WHERE created_by=$1 AND use_id=$2`, by, use).Scan(&v.ID, &v.UseID, &v.Artifact.Kind, &v.Artifact.ID, &v.Artifact.Version, &v.Artifact.WorkspaceID, &v.TemplateVersion, &v.EnvironmentID, &v.Digest, &v.CreatedBy, &v.CreatedAt)
	if e != nil {
		return v, no(e)
	}
	rows, e := r.pool.Query(c, `SELECT environment_id,user_id,artifact_kind,artifact_id,key,ciphertext,key_version,revision,updated_by,updated_at FROM environment_config_snapshot_values WHERE snapshot_id=$1 ORDER BY artifact_kind,artifact_id,key`, v.ID)
	if e != nil {
		return v, e
	}
	defer rows.Close()
	for rows.Next() {
		x, z := scanValue(rows)
		if z != nil {
			return v, z
		}
		v.FrozenValues = append(v.FrozenValues, x)
	}
	return v, rows.Err()
}
func (r *PostgresRepository) SaveSnapshot(c context.Context, v UseSnapshot) (UseSnapshot, error) {
	tx, e := r.pool.Begin(c)
	if e != nil {
		return UseSnapshot{}, e
	}
	defer tx.Rollback(c)
	var id string
	e = tx.QueryRow(c, `INSERT INTO environment_config_snapshots(id,created_by,use_id,artifact_kind,artifact_id,artifact_version,workspace_id,template_version,environment_id,digest,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) ON CONFLICT(created_by,use_id) DO NOTHING RETURNING id`, v.ID, v.CreatedBy, v.UseID, v.Artifact.Kind, v.Artifact.ID, v.Artifact.Version, v.Artifact.WorkspaceID, v.TemplateVersion, v.EnvironmentID, v.Digest, v.CreatedAt).Scan(&id)
	if errors.Is(e, pgx.ErrNoRows) {
		tx.Rollback(c)
		old, readErr := r.GetSnapshotByUseID(c, v.CreatedBy, v.UseID)
		if readErr != nil {
			return UseSnapshot{}, readErr
		}
		if old.Artifact != v.Artifact || old.EnvironmentID != v.EnvironmentID || old.TemplateVersion != v.TemplateVersion {
			return UseSnapshot{}, ErrRevisionConflict
		}
		return old, nil
	}
	if e != nil {
		return UseSnapshot{}, e
	}
	for _, x := range v.FrozenValues {
		_, e = tx.Exec(c, `INSERT INTO environment_config_snapshot_values(snapshot_id,environment_id,user_id,artifact_kind,artifact_id,key,ciphertext,key_version,revision,updated_by,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, id, x.EnvironmentID, x.UserID, x.ArtifactKind, x.ArtifactID, x.Key, x.Ciphertext, x.KeyVersion, x.Revision, x.UpdatedBy, x.UpdatedAt)
		if e != nil {
			return UseSnapshot{}, e
		}
	}
	if e = tx.Commit(c); e != nil {
		return UseSnapshot{}, e
	}
	v.RenderedContent = nil
	v.Values = nil
	return v, nil
}
