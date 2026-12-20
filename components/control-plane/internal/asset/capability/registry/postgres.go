package capabilityregistry

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MetadataRepository is the control-plane metadata persistence seam. Blobs do
// not pass through it: Release.SHA256 references a BlobStore object instead.
// ExpectedRevisions makes concurrent Draft/Tag updates fail closed rather than
// overwriting a concurrent publisher's state.
type MetadataRepository interface {
	Load(context.Context, string) (Capability, error)
	ListVisible(context.Context, string, Kind) ([]Capability, error)
	Store(context.Context, Capability, ExpectedRevisions) error
	Delete(context.Context, string, ExpectedRevisions) error
	GetSystemSetting(context.Context, string) (SystemSetting, error)
	ListEnabledSystemSettings(context.Context) ([]SystemSetting, error)
	SaveSystemSetting(context.Context, SystemSetting, uint64) error
}

type ExpectedRevisions struct {
	Draft *uint64
	Tag   *uint64
}

// PostgresRepository persists only Capability metadata. A shared pgxpool is
// injected by the control-plane composition root; this package neither opens
// connections nor owns the deployment's database credentials.
type PostgresRepository struct{ pool *pgxpool.Pool }

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, errors.New("PostgreSQL pool is required")
	}
	return &PostgresRepository{pool: pool}, nil
}

//go:embed migrations/001_capability_registry.sql
var capabilityRegistryMigration string

//go:embed migrations/002_retire_personal_scope.sql
var capabilityRegistryScopeMigration string

func (repository *PostgresRepository) Migrate(ctx context.Context) error {
	if repository == nil || repository.pool == nil {
		return errors.New("PostgreSQL repository is unavailable")
	}
	if _, err := repository.pool.Exec(ctx, capabilityRegistryMigration+"\n"+capabilityRegistryScopeMigration); err != nil {
		return fmt.Errorf("migrate capability registry: %w", err)
	}
	return nil
}

func (repository *PostgresRepository) Load(ctx context.Context, id string) (Capability, error) {
	if repository == nil || repository.pool == nil || id == "" {
		return Capability{}, ErrNotFound
	}
	return repository.load(ctx, repository.pool, id)
}

func (repository *PostgresRepository) ListVisible(ctx context.Context, workspaceID string, kind Kind) ([]Capability, error) {
	if repository == nil || repository.pool == nil || !validCapabilityList(workspaceID, kind) {
		return nil, ErrInvalid
	}
	query := `SELECT id FROM capability_registry_capabilities
WHERE (scope = 'public' OR scope = 'workspace_private' AND workspace_id = $1) AND ($2 = '' OR kind = $2)
ORDER BY kind, name`
	rows, err := repository.pool.Query(ctx, query, workspaceID, string(kind))
	if err != nil {
		return nil, fmt.Errorf("list capability metadata: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("read capability metadata IDs: %w", err)
	}
	result := make([]Capability, 0, len(ids))
	for _, id := range ids {
		capability, err := repository.Load(ctx, id)
		if err != nil {
			return nil, err
		}
		result = append(result, capability)
	}
	return result, nil
}

func (repository *PostgresRepository) Store(ctx context.Context, capability Capability, expected ExpectedRevisions) error {
	if repository == nil || repository.pool == nil || validateIdentity(capability.Scope, capability.WorkspaceID, capability.Kind, capability.Name) != nil || !activeCapabilityIdentity(capability) {
		return ErrInvalid
	}
	transaction, err := repository.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin capability metadata transaction: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	var currentDraft, currentTag uint64
	err = transaction.QueryRow(ctx, `SELECT draft_revision, tag_revision FROM capability_registry_capabilities WHERE id = $1 FOR UPDATE`, capability.ID).Scan(&currentDraft, &currentTag)
	if errors.Is(err, pgx.ErrNoRows) {
		if (expected.Draft != nil && *expected.Draft != 0) || (expected.Tag != nil && *expected.Tag != 0) {
			return ErrRevisionConflict
		}
	} else if err != nil {
		return fmt.Errorf("lock capability metadata: %w", err)
	} else if (expected.Draft != nil && currentDraft != *expected.Draft) || (expected.Tag != nil && currentTag != *expected.Tag) {
		return ErrRevisionConflict
	}
	// A Store operation may add a release or change only its lifecycle fields;
	// it can never replace the content identity of an existing version.
	existing, err := transaction.Query(ctx, `SELECT version, sha256, manifest_sha256 FROM capability_registry_releases WHERE capability_id=$1`, capability.ID)
	if err != nil {
		return fmt.Errorf("read immutable capability releases: %w", err)
	}
	immutable := map[string][2]string{}
	for existing.Next() {
		var version, sha256, manifestSHA string
		if err := existing.Scan(&version, &sha256, &manifestSHA); err != nil {
			existing.Close()
			return err
		}
		immutable[version] = [2]string{sha256, manifestSHA}
	}
	if err := existing.Err(); err != nil {
		existing.Close()
		return err
	}
	existing.Close()
	updated := map[string]Release{}
	for _, release := range capability.Releases {
		updated[release.Version] = release
	}
	for version, digest := range immutable {
		release, exists := updated[version]
		if !exists || release.SHA256 != digest[0] || release.ManifestSHA != digest[1] {
			return ErrVersionExists
		}
	}
	draft, err := marshalDraft(capability.Draft)
	if err != nil {
		return err
	}
	_, err = transaction.Exec(ctx, `INSERT INTO capability_registry_capabilities
(id, scope, workspace_id, owner_user_id, kind, name, display_name, owner, draft, draft_revision, tag_revision, source_revision, deleted, created_at, updated_at, updated_by)
VALUES ($1,$2,NULLIF($3,''),$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
ON CONFLICT (id) DO UPDATE SET scope=EXCLUDED.scope, workspace_id=EXCLUDED.workspace_id, kind=EXCLUDED.kind,
owner_user_id=EXCLUDED.owner_user_id, name=EXCLUDED.name, display_name=EXCLUDED.display_name, owner=EXCLUDED.owner, draft=EXCLUDED.draft,
draft_revision=EXCLUDED.draft_revision, tag_revision=EXCLUDED.tag_revision, source_revision=EXCLUDED.source_revision, deleted=EXCLUDED.deleted, updated_at=EXCLUDED.updated_at, updated_by=EXCLUDED.updated_by`,
		capability.ID, capability.Scope, capability.WorkspaceID, capability.OwnerUserID, capability.Kind, capability.Name, capability.DisplayName, capability.Owner, draft, draftRevision(capability.Draft), capability.TagRevision, capability.SourceRevision, capability.Deleted, capability.CreatedAt, capability.UpdatedAt, capability.UpdatedBy)
	if err != nil {
		var databaseError *pgconn.PgError
		if errors.As(err, &databaseError) && databaseError.Code == "23505" && databaseError.ConstraintName == "capability_registry_kind_name" {
			return ErrNameExists
		}
		return fmt.Errorf("write capability metadata: %w", err)
	}
	if _, err := transaction.Exec(ctx, `DELETE FROM capability_registry_releases WHERE capability_id = $1`, capability.ID); err != nil {
		return fmt.Errorf("replace capability releases: %w", err)
	}
	for _, release := range capability.Releases {
		manifest, err := json.Marshal(release.Manifest)
		if err != nil {
			return fmt.Errorf("encode capability manifest: %w", err)
		}
		if _, err := transaction.Exec(ctx, `INSERT INTO capability_registry_releases
(capability_id,version,sha256,manifest_sha256,manifest,size_bytes,published_at,deprecated_at,yanked_at)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, capability.ID, release.Version, release.SHA256, release.ManifestSHA, manifest, release.Size, release.PublishedAt, release.DeprecatedAt, release.YankedAt); err != nil {
			return fmt.Errorf("write capability release: %w", err)
		}
	}
	if _, err := transaction.Exec(ctx, `DELETE FROM capability_registry_tags WHERE capability_id = $1`, capability.ID); err != nil {
		return fmt.Errorf("replace capability tags: %w", err)
	}
	for tag, version := range capability.Tags {
		if _, err := transaction.Exec(ctx, `INSERT INTO capability_registry_tags (capability_id,name,version) VALUES ($1,$2,$3)`, capability.ID, tag, version); err != nil {
			return fmt.Errorf("write capability tag: %w", err)
		}
	}
	if err := transaction.Commit(ctx); err != nil {
		return fmt.Errorf("commit capability metadata: %w", err)
	}
	return nil
}

func (repository *PostgresRepository) Delete(ctx context.Context, id string, expected ExpectedRevisions) error {
	if repository == nil || repository.pool == nil || id == "" {
		return ErrInvalid
	}
	transaction, err := repository.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin capability delete transaction: %w", err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	var currentDraft, currentTag uint64
	err = transaction.QueryRow(ctx, `SELECT draft_revision, tag_revision FROM capability_registry_capabilities WHERE id = $1 FOR UPDATE`, id).Scan(&currentDraft, &currentTag)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lock capability metadata for delete: %w", err)
	}
	if (expected.Draft != nil && currentDraft != *expected.Draft) || (expected.Tag != nil && currentTag != *expected.Tag) {
		return ErrRevisionConflict
	}
	result, err := transaction.Exec(ctx, `DELETE FROM capability_registry_capabilities c
WHERE c.id = $1
  AND NOT EXISTS (SELECT 1 FROM capability_registry_releases r WHERE r.capability_id = c.id)
  AND NOT EXISTS (SELECT 1 FROM capability_registry_tags t WHERE t.capability_id = c.id)`, id)
	if err != nil {
		return fmt.Errorf("delete unpublished capability metadata: %w", err)
	}
	if result.RowsAffected() != 1 {
		return ErrRevisionConflict
	}
	return transaction.Commit(ctx)
}

type pgxQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func (repository *PostgresRepository) load(ctx context.Context, query pgxQuerier, id string) (Capability, error) {
	var capability Capability
	var draftRaw []byte
	err := query.QueryRow(ctx, `SELECT id,scope,COALESCE(workspace_id,''),owner_user_id,kind,name,display_name,owner,draft,tag_revision,source_revision,deleted,created_at,updated_at,updated_by
FROM capability_registry_capabilities WHERE id=$1`, id).Scan(&capability.ID, &capability.Scope, &capability.WorkspaceID, &capability.OwnerUserID, &capability.Kind, &capability.Name, &capability.DisplayName, &capability.Owner, &draftRaw, &capability.TagRevision, &capability.SourceRevision, &capability.Deleted, &capability.CreatedAt, &capability.UpdatedAt, &capability.UpdatedBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return Capability{}, ErrNotFound
	}
	if err != nil {
		return Capability{}, fmt.Errorf("read capability metadata: %w", err)
	}
	if len(draftRaw) > 0 && string(draftRaw) != "null" {
		capability.Draft = &Draft{}
		if err := json.Unmarshal(draftRaw, capability.Draft); err != nil {
			return Capability{}, fmt.Errorf("decode capability draft: %w", err)
		}
	}
	rows, err := query.Query(ctx, `SELECT version,sha256,manifest_sha256,manifest,size_bytes,published_at,deprecated_at,yanked_at
FROM capability_registry_releases WHERE capability_id=$1 ORDER BY published_at DESC`, id)
	if err != nil {
		return Capability{}, fmt.Errorf("read capability releases: %w", err)
	}
	defer rows.Close()
	capability.Releases = []Release{}
	for rows.Next() {
		var release Release
		var manifestRaw []byte
		if err := rows.Scan(&release.Version, &release.SHA256, &release.ManifestSHA, &manifestRaw, &release.Size, &release.PublishedAt, &release.DeprecatedAt, &release.YankedAt); err != nil {
			return Capability{}, err
		}
		if err := json.Unmarshal(manifestRaw, &release.Manifest); err != nil {
			return Capability{}, fmt.Errorf("decode capability manifest: %w", err)
		}
		capability.Releases = append(capability.Releases, release)
	}
	if err := rows.Err(); err != nil {
		return Capability{}, err
	}
	tags, err := query.Query(ctx, `SELECT name,version FROM capability_registry_tags WHERE capability_id=$1`, id)
	if err != nil {
		return Capability{}, fmt.Errorf("read capability tags: %w", err)
	}
	defer tags.Close()
	capability.Tags = map[string]string{}
	for tags.Next() {
		var name, version string
		if err := tags.Scan(&name, &version); err != nil {
			return Capability{}, err
		}
		capability.Tags[name] = version
	}
	if err := tags.Err(); err != nil {
		return Capability{}, err
	}
	sort.Slice(capability.Releases, func(i, j int) bool {
		return compareVersion(capability.Releases[i].Version, capability.Releases[j].Version) > 0
	})
	return capability, nil
}

func marshalDraft(draft *Draft) ([]byte, error) {
	if draft == nil {
		return nil, nil
	}
	value, err := json.Marshal(draft)
	if err != nil {
		return nil, fmt.Errorf("encode capability draft: %w", err)
	}
	return value, nil
}
func draftRevision(draft *Draft) uint64 {
	if draft == nil {
		return 0
	}
	return draft.Revision
}
