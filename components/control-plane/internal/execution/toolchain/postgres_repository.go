package toolchain

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_toolchain_catalog.sql
var migration string

type pgQuerier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}
type PostgresRepository struct{ q pgQuerier }

func NewPostgresRepository(pool *pgxpool.Pool) *PostgresRepository {
	return &PostgresRepository{q: pool}
}
func (r *PostgresRepository) Migrate(ctx context.Context) error {
	_, err := r.q.Exec(ctx, migration)
	return err
}
func nf(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
func scanRelease(row interface{ Scan(...any) error }) (Release, error) {
	var v Release
	var activation []byte
	if err := row.Scan(&v.ID, &v.Kind, &v.Version, &v.Platform, &v.RunnerImageDigest, &activation, &v.PublishedBy, &v.PublishedAt); err != nil {
		return Release{}, nf(err)
	}
	if err := json.Unmarshal(activation, &v.Activation); err != nil {
		return Release{}, err
	}
	return v, nil
}

const releaseCols = "id,kind,version,platform,runner_image_digest,activation,published_by,published_at"

func (r *PostgresRepository) GetRelease(ctx context.Context, id string) (Release, error) {
	return scanRelease(r.q.QueryRow(ctx, "SELECT "+releaseCols+" FROM toolchain_releases WHERE id=$1", id))
}
func (r *PostgresRepository) ListReleases(ctx context.Context) ([]Release, error) {
	rows, err := r.q.Query(ctx, "SELECT "+releaseCols+" FROM toolchain_releases ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Release
	for rows.Next() {
		v, e := scanRelease(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (r *PostgresRepository) PublishRelease(ctx context.Context, v Release) (Release, error) {
	if v.Validate() != nil {
		return Release{}, ErrInvalid
	}
	a, _ := json.Marshal(v.Activation)
	saved, err := scanRelease(r.q.QueryRow(ctx, "INSERT INTO toolchain_releases(id,kind,version,platform,runner_image_digest,activation,published_by,published_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING RETURNING "+releaseCols, v.ID, v.Kind, v.Version, v.Platform, v.RunnerImageDigest, a, v.PublishedBy, v.PublishedAt))
	if errors.Is(err, ErrNotFound) {
		return Release{}, ErrReleaseExists
	}
	return saved, err
}

const profileCols = "id,name,endpoints,public_fallback,credential_ref,ca_ref,revision,updated_by,updated_at"

func scanProfile(row interface{ Scan(...any) error }) (SourceProfile, error) {
	var v SourceProfile
	var endpoints []byte
	if err := row.Scan(&v.ID, &v.Name, &endpoints, &v.PublicFallback, &v.CredentialRef, &v.CARef, &v.Revision, &v.UpdatedBy, &v.UpdatedAt); err != nil {
		return SourceProfile{}, nf(err)
	}
	if err := json.Unmarshal(endpoints, &v.Endpoints); err != nil {
		return SourceProfile{}, err
	}
	return v, nil
}
func (r *PostgresRepository) GetSourceProfile(ctx context.Context, id string) (SourceProfile, error) {
	return scanProfile(r.q.QueryRow(ctx, "SELECT "+profileCols+" FROM dependency_source_profiles WHERE id=$1", id))
}
func (r *PostgresRepository) ListSourceProfiles(ctx context.Context) ([]SourceProfile, error) {
	rows, err := r.q.Query(ctx, "SELECT "+profileCols+" FROM dependency_source_profiles ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SourceProfile
	for rows.Next() {
		v, e := scanProfile(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (r *PostgresRepository) SaveSourceProfile(ctx context.Context, v SourceProfile, expected uint64) (SourceProfile, error) {
	if v.Validate() != nil {
		return SourceProfile{}, ErrInvalid
	}
	e, _ := json.Marshal(v.Endpoints)
	var row pgx.Row
	if expected == 0 {
		row = r.q.QueryRow(ctx, "INSERT INTO dependency_source_profiles(id,name,endpoints,public_fallback,credential_ref,ca_ref,revision,updated_by,updated_at) VALUES($1,$2,$3,$4,$5,$6,1,$7,$8) ON CONFLICT DO NOTHING RETURNING "+profileCols, v.ID, v.Name, e, v.PublicFallback, v.CredentialRef, v.CARef, v.UpdatedBy, v.UpdatedAt)
	} else {
		row = r.q.QueryRow(ctx, "UPDATE dependency_source_profiles SET name=$2,endpoints=$3,public_fallback=$4,credential_ref=$5,ca_ref=$6,revision=revision+1,updated_by=$7,updated_at=$8 WHERE id=$1 AND revision=$9 RETURNING "+profileCols, v.ID, v.Name, e, v.PublicFallback, v.CredentialRef, v.CARef, v.UpdatedBy, v.UpdatedAt, expected)
	}
	saved, err := scanProfile(row)
	if errors.Is(err, ErrNotFound) {
		return SourceProfile{}, ErrRevisionConflict
	}
	return saved, err
}

const policyCols = "workspace_id,allowed_release_ids,defaults,source_profile_id,revision,updated_by,updated_at"

func scanPolicy(row interface{ Scan(...any) error }) (WorkspacePolicy, error) {
	var v WorkspacePolicy
	var allowed, defaults []byte
	if err := row.Scan(&v.WorkspaceID, &allowed, &defaults, &v.SourceProfileID, &v.Revision, &v.UpdatedBy, &v.UpdatedAt); err != nil {
		return WorkspacePolicy{}, nf(err)
	}
	if err := json.Unmarshal(allowed, &v.AllowedReleaseIDs); err != nil {
		return WorkspacePolicy{}, err
	}
	if err := json.Unmarshal(defaults, &v.Defaults); err != nil {
		return WorkspacePolicy{}, err
	}
	return v, nil
}
func (r *PostgresRepository) GetPolicy(ctx context.Context, id string) (WorkspacePolicy, error) {
	return scanPolicy(r.q.QueryRow(ctx, "SELECT "+policyCols+" FROM workspace_toolchain_policies WHERE workspace_id=$1", id))
}
func (r *PostgresRepository) SavePolicy(ctx context.Context, v WorkspacePolicy, expected uint64) (WorkspacePolicy, error) {
	if v.Validate() != nil {
		return WorkspacePolicy{}, ErrInvalid
	}
	a, _ := json.Marshal(v.AllowedReleaseIDs)
	d, _ := json.Marshal(v.Defaults)
	var row pgx.Row
	if expected == 0 {
		row = r.q.QueryRow(ctx, "INSERT INTO workspace_toolchain_policies(workspace_id,allowed_release_ids,defaults,source_profile_id,revision,updated_by,updated_at) VALUES($1,$2,$3,$4,1,$5,$6) ON CONFLICT DO NOTHING RETURNING "+policyCols, v.WorkspaceID, a, d, v.SourceProfileID, v.UpdatedBy, v.UpdatedAt)
	} else {
		row = r.q.QueryRow(ctx, "UPDATE workspace_toolchain_policies SET allowed_release_ids=$2,defaults=$3,source_profile_id=$4,revision=revision+1,updated_by=$5,updated_at=$6 WHERE workspace_id=$1 AND revision=$7 RETURNING "+policyCols, v.WorkspaceID, a, d, v.SourceProfileID, v.UpdatedBy, v.UpdatedAt, expected)
	}
	saved, err := scanPolicy(row)
	if errors.Is(err, ErrNotFound) {
		return WorkspacePolicy{}, ErrRevisionConflict
	}
	return saved, err
}

var _ Repository = (*PostgresRepository)(nil)
