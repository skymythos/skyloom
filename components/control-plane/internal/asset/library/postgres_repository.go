package assetlibrary

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

type PostgresRepository struct {
	transaction pgx.Tx
	pool        *pgxpool.Pool
}

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, ErrInvalid
	}
	return &PostgresRepository{pool: pool}, nil
}

func (r *PostgresRepository) Migrate(ctx context.Context) error {
	paths, err := fs.Glob(migrationFiles, "migrations/*.sql")
	if err != nil {
		return fmt.Errorf("list Marketplace asset migrations: %w", err)
	}
	sort.Strings(paths)
	for _, path := range paths {
		body, readErr := migrationFiles.ReadFile(path)
		if readErr != nil {
			return fmt.Errorf("read Marketplace asset migration %s: %w", path, readErr)
		}
		if _, err = r.pool.Exec(ctx, string(body)); err != nil {
			return fmt.Errorf("migrate Marketplace asset %s: %w", path, err)
		}
	}
	return nil
}

func (r *PostgresRepository) Create(ctx context.Context, value Asset) (Asset, error) {
	tx, err := r.beginTransaction(ctx)
	if err != nil {
		return Asset{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, `INSERT INTO marketplace_assets(id,kind,name,display_name,current_scope,status,author_user_id,origin_workspace_id,maintenance_workspace_id,latest_version,tag_revision,revision,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,NULLIF($11,''),NULLIF($12,''),$13,$14,$8,$9,$10)`, value.ID, value.Kind, value.Name, value.DisplayName, value.Scope, value.Status, value.AuthorUserID, value.Revision, value.CreatedAt, value.UpdatedAt, value.OriginWorkspaceID, value.MaintenanceWorkspaceID, value.LatestVersion, value.TagRevision)
	if err != nil {
		return Asset{}, mapPostgresError(err)
	}
	if value.Draft == nil {
		return Asset{}, ErrInvalid
	}
	if _, err = tx.Exec(ctx, `INSERT INTO marketplace_asset_drafts(asset_id,content,revision,updated_by,updated_at) VALUES($1,$2,$3,$4,$5)`, value.ID, value.Draft.Content, value.Draft.Revision, value.Draft.UpdatedBy, value.Draft.UpdatedAt); err != nil {
		return Asset{}, mapPostgresError(err)
	}
	if err = insertReleases(ctx, tx, value); err != nil {
		return Asset{}, err
	}
	subjectID := value.MaintenanceWorkspaceID
	if _, err = tx.Exec(ctx, `INSERT INTO marketplace_asset_aliases(scope,subject_id,kind,name,asset_id,is_authority,created_at) VALUES($1,$2,$3,$4,$5,true,$6)`, value.Scope, subjectID, value.Kind, value.Name, value.ID, value.CreatedAt); err != nil {
		return Asset{}, mapPostgresError(err)
	}
	if err = insertEvent(ctx, tx, value, "asset.created", value.AuthorUserID); err != nil {
		return Asset{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Asset{}, err
	}
	return value.clone(), nil
}

func (r *PostgresRepository) Get(ctx context.Context, assetID string) (Asset, error) {
	return loadAsset(ctx, r.reader(), assetID)
}

func (r *PostgresRepository) List(ctx context.Context, filter ListFilter) ([]Asset, error) {
	query := ` WHERE current_scope=$1 AND status='active'`
	args := []any{filter.Scope}
	if filter.Kind != "" {
		query += ` AND kind=$2`
		args = append(args, filter.Kind)
	}
	nextArgument := len(args) + 1
	switch filter.Scope {
	case ScopeWorkspace:
		query += ` AND maintenance_workspace_id=$` + strconv.Itoa(nextArgument)
		args = append(args, filter.WorkspaceID)
	case ScopePublic:
	default:
		return nil, ErrInvalid
	}
	if r.transaction != nil {
		return loadAssetsFrom(ctx, r.transaction, query+` ORDER BY updated_at DESC,id`, args)
	}
	return loadAssets(ctx, r.pool, query+` ORDER BY updated_at DESC,id`, args)
}

func (r *PostgresRepository) Save(ctx context.Context, value Asset, expectedRevision uint64, action string) (Asset, error) {
	tx, err := r.beginTransaction(ctx)
	if err != nil {
		return Asset{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	command, err := tx.Exec(ctx, `UPDATE marketplace_assets SET kind=$2,name=$3,display_name=$4,current_scope=$5,status=$6,origin_workspace_id=NULLIF($7,''),maintenance_workspace_id=NULLIF($8,''),latest_version=$9,tag_revision=$10,revision=$11,updated_at=$12 WHERE id=$1 AND revision=$13 AND current_scope IN ('workspace','public')`, value.ID, value.Kind, value.Name, value.DisplayName, value.Scope, value.Status, value.OriginWorkspaceID, value.MaintenanceWorkspaceID, value.LatestVersion, value.TagRevision, value.Revision, value.UpdatedAt, expectedRevision)
	if err != nil {
		return Asset{}, mapPostgresError(err)
	}
	if command.RowsAffected() != 1 || value.Revision != expectedRevision+1 {
		return Asset{}, ErrRevisionConflict
	}
	if value.Draft == nil {
		return Asset{}, ErrInvalid
	}
	_, err = tx.Exec(ctx, `INSERT INTO marketplace_asset_drafts(asset_id,content,revision,updated_by,updated_at) VALUES($1,$2,$3,$4,$5) ON CONFLICT(asset_id) DO UPDATE SET content=EXCLUDED.content,revision=EXCLUDED.revision,updated_by=EXCLUDED.updated_by,updated_at=EXCLUDED.updated_at`, value.ID, value.Draft.Content, value.Draft.Revision, value.Draft.UpdatedBy, value.Draft.UpdatedAt)
	if err != nil {
		return Asset{}, mapPostgresError(err)
	}
	if err = insertReleases(ctx, tx, value); err != nil {
		return Asset{}, err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM marketplace_asset_maintainers WHERE asset_id=$1`, value.ID); err != nil {
		return Asset{}, err
	}
	actor := value.Draft.UpdatedBy
	if len(value.MaintainerUserIDs) > 0 {
		batch := &pgx.Batch{}
		for _, userID := range value.MaintainerUserIDs {
			batch.Queue(`INSERT INTO marketplace_asset_maintainers(asset_id,user_id,granted_by,granted_at) VALUES($1,$2,$3,$4)`, value.ID, userID, actor, value.UpdatedAt)
		}
		results := tx.SendBatch(ctx, batch)
		for range value.MaintainerUserIDs {
			if _, err = results.Exec(); err != nil {
				_ = results.Close()
				return Asset{}, mapPostgresError(err)
			}
		}
		if err = results.Close(); err != nil {
			return Asset{}, mapPostgresError(err)
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE marketplace_asset_aliases SET is_authority=false WHERE asset_id=$1`, value.ID); err != nil {
		return Asset{}, err
	}
	if value.Status == StatusDeleted {
		if _, err = tx.Exec(ctx, `DELETE FROM marketplace_asset_aliases WHERE asset_id=$1`, value.ID); err != nil {
			return Asset{}, err
		}
	}
	if value.Status == StatusActive {
		subjectID := value.MaintenanceWorkspaceID
		command, err = tx.Exec(ctx, `INSERT INTO marketplace_asset_aliases(scope,subject_id,kind,name,asset_id,is_authority,created_at) VALUES($1,$2,$3,$4,$5,true,$6) ON CONFLICT(scope,subject_id,kind,name) DO NOTHING`, value.Scope, subjectID, value.Kind, value.Name, value.ID, value.UpdatedAt)
		if err != nil {
			return Asset{}, mapPostgresError(err)
		}
		if command.RowsAffected() == 0 {
			var aliasedAssetID string
			if err = tx.QueryRow(ctx, `SELECT asset_id::text FROM marketplace_asset_aliases WHERE scope=$1 AND subject_id=$2 AND kind=$3 AND name=$4`, value.Scope, subjectID, value.Kind, value.Name).Scan(&aliasedAssetID); err != nil {
				return Asset{}, err
			}
			if aliasedAssetID != value.ID {
				return Asset{}, ErrRevisionConflict
			}
			if _, err = tx.Exec(ctx, `UPDATE marketplace_asset_aliases SET is_authority=true WHERE scope=$1 AND subject_id=$2 AND kind=$3 AND name=$4 AND asset_id=$5`, value.Scope, subjectID, value.Kind, value.Name, value.ID); err != nil {
				return Asset{}, err
			}
		}
	}
	if action == "asset.promoted" && len(value.Releases) > 0 {
		actor = value.Releases[len(value.Releases)-1].PublishedBy
	}
	if err = insertEvent(ctx, tx, value, action, actor); err != nil {
		return Asset{}, err
	}
	loaded, err := loadAsset(ctx, tx, value.ID)
	if err != nil {
		return Asset{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Asset{}, err
	}
	return loaded, nil
}

func insertReleases(ctx context.Context, tx pgx.Tx, value Asset) error {
	for _, release := range value.Releases {
		command, err := tx.Exec(ctx, `INSERT INTO marketplace_asset_releases(id,asset_id,version,scope,workspace_id,content,digest,notes,published_by,published_at) VALUES($1,$2,$3,$4,NULLIF($5,''),$6,$7,$8,$9,$10) ON CONFLICT(asset_id,version) DO NOTHING`, release.ID, value.ID, release.Version, release.Scope, release.WorkspaceID, release.Content, release.Digest, release.Notes, release.PublishedBy, release.PublishedAt)
		if err != nil {
			return mapPostgresError(err)
		}
		if command.RowsAffected() != 0 {
			continue
		}
		var digest string
		if err = tx.QueryRow(ctx, `SELECT digest FROM marketplace_asset_releases WHERE asset_id=$1 AND version=$2`, value.ID, release.Version).Scan(&digest); err != nil {
			return err
		}
		if digest != release.Digest {
			return ErrVersionExists
		}
	}
	return nil
}

type queryer interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

const assetColumns = `id::text,kind,name,display_name,current_scope,status,author_user_id::text,COALESCE(origin_workspace_id,''),COALESCE(maintenance_workspace_id,''),latest_version,tag_revision,revision,created_at,updated_at`

const (
	draftColumns   = `content,revision,updated_by::text,updated_at`
	releaseColumns = `id::text,asset_id::text,version,scope,COALESCE(workspace_id,''),content,digest,notes,published_by::text,published_at`
)

func scanAsset(row pgx.Row) (Asset, error) {
	var value Asset
	err := row.Scan(&value.ID, &value.Kind, &value.Name, &value.DisplayName, &value.Scope, &value.Status, &value.AuthorUserID, &value.OriginWorkspaceID, &value.MaintenanceWorkspaceID, &value.LatestVersion, &value.TagRevision, &value.Revision, &value.CreatedAt, &value.UpdatedAt)
	return value, err
}

func scanDraft(row pgx.Row) (*Draft, error) {
	var content []byte
	var draft Draft
	if err := row.Scan(&content, &draft.Revision, &draft.UpdatedBy, &draft.UpdatedAt); err != nil {
		return nil, err
	}
	draft.Content = append(json.RawMessage(nil), content...)
	return &draft, nil
}

func scanRelease(row pgx.Row) (Release, error) {
	var release Release
	var raw []byte
	err := row.Scan(&release.ID, &release.AssetID, &release.Version, &release.Scope, &release.WorkspaceID, &raw, &release.Digest, &release.Notes, &release.PublishedBy, &release.PublishedAt)
	release.Content = append(json.RawMessage(nil), raw...)
	return release, err
}

func loadAsset(ctx context.Context, q queryer, assetID string) (Asset, error) {
	value, err := scanAsset(q.QueryRow(ctx, `SELECT `+assetColumns+` FROM marketplace_assets WHERE id=$1 AND current_scope IN ('workspace','public')`, assetID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Asset{}, ErrNotFound
	}
	if err != nil {
		return Asset{}, mapPostgresError(err)
	}
	draft, err := scanDraft(q.QueryRow(ctx, `SELECT `+draftColumns+` FROM marketplace_asset_drafts WHERE asset_id=$1`, assetID))
	if err == nil {
		value.Draft = draft
		value.UpdatedBy = draft.UpdatedBy
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return Asset{}, mapPostgresError(err)
	}
	// 子表按数据库返回的规范 ID 分组，调用方传入的 UUID 写法可以不同。
	releases, err := collectReleases(ctx, q, `WHERE asset_id=$1`, value.ID)
	if err != nil {
		return Asset{}, err
	}
	value.Releases = releases[value.ID]
	if value.Releases == nil {
		value.Releases = []Release{}
	}
	maintainers, err := collectMaintainers(ctx, q, value.ID)
	if err != nil {
		return Asset{}, err
	}
	value.MaintainerUserIDs = maintainers[value.ID]
	if value.MaintainerUserIDs == nil {
		value.MaintainerUserIDs = []string{}
	}
	return value, nil
}

// collectReleases 读取条件命中的 Release，按资产分组，组内顺序是发布时间、版本、ID。
func collectReleases(ctx context.Context, q queryer, where string, args ...any) (map[string][]Release, error) {
	rows, err := q.Query(ctx, `SELECT `+releaseColumns+` FROM marketplace_asset_releases `+where+` ORDER BY published_at,version,id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Release{}
	for rows.Next() {
		release, scanErr := scanRelease(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out[release.AssetID] = append(out[release.AssetID], release)
	}
	return out, rows.Err()
}

// collectMaintainers 读取一个或多个资产的维护者，按资产分组，组内按用户 ID 排序。
func collectMaintainers(ctx context.Context, q queryer, assetIDs ...string) (map[string][]string, error) {
	rows, err := q.Query(ctx, `SELECT asset_id::text,user_id::text FROM marketplace_asset_maintainers WHERE asset_id=ANY($1::uuid[]) ORDER BY user_id`, assetIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var assetID, userID string
		if err = rows.Scan(&assetID, &userID); err != nil {
			return nil, err
		}
		out[assetID] = append(out[assetID], userID)
	}
	return out, rows.Err()
}

func insertEvent(ctx context.Context, tx pgx.Tx, value Asset, action, actor string) error {
	details, _ := json.Marshal(map[string]any{"scope": value.Scope, "version": value.LatestVersion})
	_, err := tx.Exec(ctx, `INSERT INTO marketplace_asset_events(id,asset_id,action,actor_user_id,revision,details,occurred_at) VALUES($1,$2,$3,$4,$5,$6,$7)`, uuid.NewString(), value.ID, action, actor, value.Revision, details, value.UpdatedAt)
	return mapPostgresError(err)
}

func mapPostgresError(err error) error {
	if err == nil {
		return nil
	}
	var postgresError *pgconn.PgError
	if errors.As(err, &postgresError) {
		switch postgresError.Code {
		case "23505":
			if postgresError.ConstraintName == "marketplace_assets_kind_name_unique" {
				return ErrNameExists
			}
			if strings.Contains(postgresError.ConstraintName, "releases") {
				return ErrVersionExists
			}
			return ErrRevisionConflict
		case "23503", "23514", "22P02":
			return ErrInvalid
		}
	}
	return err
}
