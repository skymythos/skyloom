package stageregistry

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/versioned"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/001_stage_registry.sql
var stageRegistryMigration string

//go:embed migrations/002_visibility.sql
var stageVisibilityMigration string

//go:embed migrations/003_audit.sql
var stageAuditMigration string

//go:embed migrations/004_remove_default_worknodes.sql
var stageRetireDefaultSeedsMigration string

// PostgresRepository is the production authority for workspace WorkNode metadata.
// NewMemory remains deliberately available only to fast, isolated unit tests.
type PostgresRepository struct{ pool *pgxpool.Pool }

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, ErrInvalid
	}
	return &PostgresRepository{pool: pool}, nil
}

func (r *PostgresRepository) Migrate(ctx context.Context) error {
	if r == nil || r.pool == nil {
		return ErrInvalid
	}
	_, err := r.pool.Exec(ctx, stageRegistryMigration+stageVisibilityMigration+stageAuditMigration+stageRetireDefaultSeedsMigration)
	return err
}

func (r *PostgresRepository) List(ctx context.Context, workspaceID string) ([]Definition, error) {
	if r == nil || r.pool == nil || strings.TrimSpace(workspaceID) == "" {
		return nil, ErrInvalid
	}
	rows, err := r.pool.Query(ctx, `SELECT workspace_id,name FROM workflow_stage_definitions WHERE workspace_id=$1 OR scope='public' ORDER BY name,workspace_id`, workspaceID)
	if err != nil {
		return nil, err
	}
	keys, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Definition, error) {
		var key Definition
		err := row.Scan(&key.WorkspaceID, &key.Name)
		return key, err
	})
	if err != nil {
		return nil, err
	}
	return r.loadVisible(ctx, workspaceID, keys)
}

func (r *PostgresRepository) SaveDraft(ctx context.Context, request SaveDraftRequest) (Definition, error) {
	if r == nil || r.pool == nil || request.WorkspaceID == "" || !namePattern.MatchString(request.Name) || validateSpec(request.Spec) != nil || !validScope(request.Scope) || (request.SuggestedVersion != "" && !versioned.ValidSemVer(request.SuggestedVersion)) {
		return Definition{}, ErrInvalid
	}
	if err := authorizeWrite(ctx, request.WorkspaceID); err != nil {
		return Definition{}, err
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Definition{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, `INSERT INTO workflow_stage_definitions(workspace_id,name,created_by,created_at) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, request.WorkspaceID, request.Name, auditActor(ctx), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return Definition{}, err
	}
	var raw []byte
	if err = tx.QueryRow(ctx, `SELECT draft FROM workflow_stage_definitions WHERE workspace_id=$1 AND name=$2 FOR UPDATE`, request.WorkspaceID, request.Name).Scan(&raw); err != nil {
		return Definition{}, err
	}
	state := versioned.State[Spec]{}
	if len(raw) > 0 {
		var draft Draft
		if err = json.Unmarshal(raw, &draft); err != nil {
			return Definition{}, fmt.Errorf("decode worknode draft: %w", err)
		}
		state.Draft = &draft
	}
	state, violation := versionEngine(time.Now).SaveDraft(state, versioned.SaveDraftRequest[Spec]{ExpectedRevision: request.ExpectedRevision, BaseVersion: request.BaseVersion, SuggestedVersion: request.SuggestedVersion, Spec: request.Spec})
	if violation != versioned.ViolationNone {
		return Definition{}, versionError(violation)
	}
	raw, err = json.Marshal(state.Draft)
	if err != nil {
		return Definition{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE workflow_stage_definitions SET draft=$3,scope=COALESCE(NULLIF($4,''),scope),updated_by=$5,updated_at=$6 WHERE workspace_id=$1 AND name=$2`, request.WorkspaceID, request.Name, raw, request.Scope, auditActor(ctx), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return Definition{}, err
	}
	definition, err := r.loadDefinition(ctx, tx, request.WorkspaceID, request.Name)
	if err != nil {
		return Definition{}, err
	}
	if request.SaveCurrent {
		definition, err = persistCurrent(ctx, tx, request, definition)
		if err != nil {
			return Definition{}, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return Definition{}, err
	}
	return definition, nil
}

func (r *PostgresRepository) Delete(ctx context.Context, request DeleteRequest) error {
	if r == nil || r.pool == nil || request.WorkspaceID == "" || request.Name == "" {
		return ErrInvalid
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var raw []byte
	var createdBy string
	var tagRevision uint64
	err = tx.QueryRow(ctx, `SELECT draft,tag_revision,created_by FROM workflow_stage_definitions WHERE workspace_id=$1 AND name=$2 FOR UPDATE`, request.WorkspaceID, request.Name).Scan(&raw, &tagRevision, &createdBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := authorizeDelete(ctx, request.WorkspaceID, createdBy); err != nil {
		return err
	}
	draftRevision := uint64(0)
	if len(raw) != 0 {
		var draft Draft
		if err = json.Unmarshal(raw, &draft); err != nil {
			return err
		}
		draftRevision = draft.Revision
	}
	if draftRevision != request.ExpectedDraftRev || tagRevision != request.ExpectedTagRev {
		return ErrRevisionConflict
	}
	if _, err = tx.Exec(ctx, `DELETE FROM workflow_stage_tags WHERE workspace_id=$1 AND name=$2`, request.WorkspaceID, request.Name); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM workflow_stage_releases WHERE workspace_id=$1 AND name=$2`, request.WorkspaceID, request.Name); err != nil {
		return err
	}
	result, err := tx.Exec(ctx, `DELETE FROM workflow_stage_definitions WHERE workspace_id=$1 AND name=$2`, request.WorkspaceID, request.Name)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrNotFound
	}
	return tx.Commit(ctx)
}

func (r *PostgresRepository) DiscardDraft(ctx context.Context, workspaceID, name string, expectedRevision uint64) error {
	if r == nil || r.pool == nil || workspaceID == "" || name == "" {
		return ErrInvalid
	}
	if err := authorizeWrite(ctx, workspaceID); err != nil {
		return err
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var raw []byte
	var createdBy string
	if err = tx.QueryRow(ctx, `SELECT draft,created_by FROM workflow_stage_definitions WHERE workspace_id=$1 AND name=$2 FOR UPDATE`, workspaceID, name).Scan(&raw, &createdBy); errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	var draft Draft
	if len(raw) == 0 {
		return ErrNotFound
	}
	if err = json.Unmarshal(raw, &draft); err != nil {
		return err
	}
	var releases int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM workflow_stage_releases WHERE workspace_id=$1 AND name=$2`, workspaceID, name).Scan(&releases); err != nil {
		return err
	}
	_, deleteDefinition, violation := versionEngine(time.Now).DiscardDraft(versioned.State[Spec]{Draft: &draft, Releases: make([]Release, releases)}, expectedRevision)
	if violation != versioned.ViolationNone {
		return versionError(violation)
	}
	if deleteDefinition {
		if err := authorizeDelete(ctx, workspaceID, createdBy); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM workflow_stage_definitions WHERE workspace_id=$1 AND name=$2`, workspaceID, name)
	} else {
		_, err = tx.Exec(ctx, `UPDATE workflow_stage_definitions SET draft=NULL,updated_by=$3,updated_at=$4 WHERE workspace_id=$1 AND name=$2`, workspaceID, name, auditActor(ctx), time.Now().UTC().Format(time.RFC3339Nano))
	}
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *PostgresRepository) Publish(ctx context.Context, request PublishRequest) (Definition, error) {
	if r == nil || r.pool == nil || request.WorkspaceID == "" || request.Name == "" || !versioned.ValidSemVer(request.Version) || strings.TrimSpace(request.Notes) == "" {
		return Definition{}, ErrInvalid
	}
	if err := authorizeWrite(ctx, request.WorkspaceID); err != nil {
		return Definition{}, err
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Definition{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var raw []byte
	var tagRevision uint64
	err = tx.QueryRow(ctx, `SELECT draft,tag_revision FROM workflow_stage_definitions WHERE workspace_id=$1 AND name=$2 FOR UPDATE`, request.WorkspaceID, request.Name).Scan(&raw, &tagRevision)
	if errors.Is(err, pgx.ErrNoRows) || len(raw) == 0 {
		return Definition{}, ErrNotFound
	}
	if err != nil {
		return Definition{}, err
	}
	var draft Draft
	if err = json.Unmarshal(raw, &draft); err != nil {
		return Definition{}, err
	}
	state, violation, err := versionEngine(time.Now).Publish(versioned.State[Spec]{Draft: &draft, Tags: map[string]string{}, TagRevision: tagRevision}, versioned.PublishRequest{ExpectedRevision: request.ExpectedRevision, ExpectedTagRevision: request.ExpectedTagRev, Version: request.Version, Notes: request.Notes, UpdateLatest: request.UpdateLatest})
	if err != nil {
		return Definition{}, err
	}
	if violation != versioned.ViolationNone {
		return Definition{}, versionError(violation)
	}
	release := state.Releases[0]
	spec, err := json.Marshal(release.Spec)
	if err != nil {
		return Definition{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO workflow_stage_releases(workspace_id,name,version,spec,digest,published_at,notes) VALUES($1,$2,$3,$4,$5,$6,$7)`, request.WorkspaceID, request.Name, release.Version, spec, release.Digest, release.PublishedAt, release.Notes)
	if isUnique(err) {
		return Definition{}, ErrVersionExists
	}
	if err != nil {
		return Definition{}, err
	}
	if request.UpdateLatest {
		if _, err = tx.Exec(ctx, `INSERT INTO workflow_stage_tags(workspace_id,name,tag,version) VALUES($1,$2,'latest',$3) ON CONFLICT(workspace_id,name,tag) DO UPDATE SET version=EXCLUDED.version`, request.WorkspaceID, request.Name, request.Version); err != nil {
			return Definition{}, err
		}
		_, err = tx.Exec(ctx, `UPDATE workflow_stage_definitions SET draft=NULL,tag_revision=$3 WHERE workspace_id=$1 AND name=$2`, request.WorkspaceID, request.Name, state.TagRevision)
	} else {
		_, err = tx.Exec(ctx, `UPDATE workflow_stage_definitions SET draft=NULL WHERE workspace_id=$1 AND name=$2`, request.WorkspaceID, request.Name)
	}
	if err != nil {
		return Definition{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE workflow_stage_definitions SET updated_by=$3,updated_at=$4 WHERE workspace_id=$1 AND name=$2`, request.WorkspaceID, request.Name, auditActor(ctx), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return Definition{}, err
	}
	definition, err := r.loadDefinition(ctx, tx, request.WorkspaceID, request.Name)
	if err != nil {
		return Definition{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Definition{}, err
	}
	return definition, nil
}

func (r *PostgresRepository) MoveTag(ctx context.Context, request MoveTagRequest) (Definition, error) {
	if r == nil || r.pool == nil || request.WorkspaceID == "" || request.Name == "" || !namePattern.MatchString(request.Tag) || !versioned.ValidSemVer(request.Version) {
		return Definition{}, ErrInvalid
	}
	if err := authorizeWrite(ctx, request.WorkspaceID); err != nil {
		return Definition{}, err
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Definition{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var tagRevision uint64
	err = tx.QueryRow(ctx, `SELECT tag_revision FROM workflow_stage_definitions WHERE workspace_id=$1 AND name=$2 FOR UPDATE`, request.WorkspaceID, request.Name).Scan(&tagRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		return Definition{}, ErrNotFound
	}
	if err != nil {
		return Definition{}, err
	}
	var found bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workflow_stage_releases WHERE workspace_id=$1 AND name=$2 AND version=$3)`, request.WorkspaceID, request.Name, request.Version).Scan(&found); err != nil {
		return Definition{}, err
	}
	releases := []Release(nil)
	if found {
		releases = []Release{{Version: request.Version}}
	}
	state, violation := versionEngine(time.Now).MoveTag(versioned.State[Spec]{Releases: releases, Tags: map[string]string{}, TagRevision: tagRevision}, versioned.MoveTagRequest{Tag: request.Tag, Version: request.Version, ExpectedTagRevision: request.ExpectedRevision})
	if violation != versioned.ViolationNone {
		return Definition{}, versionError(violation)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO workflow_stage_tags(workspace_id,name,tag,version) VALUES($1,$2,$3,$4) ON CONFLICT(workspace_id,name,tag) DO UPDATE SET version=EXCLUDED.version`, request.WorkspaceID, request.Name, request.Tag, request.Version); err != nil {
		return Definition{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE workflow_stage_definitions SET tag_revision=$3 WHERE workspace_id=$1 AND name=$2`, request.WorkspaceID, request.Name, state.TagRevision); err != nil {
		return Definition{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE workflow_stage_definitions SET updated_by=$3,updated_at=$4 WHERE workspace_id=$1 AND name=$2`, request.WorkspaceID, request.Name, auditActor(ctx), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return Definition{}, err
	}
	definition, err := r.loadDefinition(ctx, tx, request.WorkspaceID, request.Name)
	if err != nil {
		return Definition{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Definition{}, err
	}
	return definition, nil
}

type stageQuery interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

func (r *PostgresRepository) loadDefinition(ctx context.Context, q stageQuery, workspaceID, name string) (Definition, error) {
	return r.scanDefinition(ctx, q, workspaceID, q.QueryRow(ctx, `SELECT name,draft,tag_revision,scope,created_by,updated_by,created_at,updated_at FROM workflow_stage_definitions WHERE workspace_id=$1 AND name=$2`, workspaceID, name))
}
func (r *PostgresRepository) scanDefinition(ctx context.Context, q stageQuery, workspaceID string, row interface{ Scan(...any) error }) (Definition, error) {
	var definition Definition
	var raw []byte
	if err := row.Scan(&definition.Name, &raw, &definition.TagRev, &definition.Scope, &definition.CreatedBy, &definition.UpdatedBy, &definition.CreatedAt, &definition.UpdatedAt); errors.Is(err, pgx.ErrNoRows) {
		return Definition{}, ErrNotFound
	} else if err != nil {
		return Definition{}, err
	}
	if len(raw) > 0 {
		var draft Draft
		if err := json.Unmarshal(raw, &draft); err != nil {
			return Definition{}, err
		}
		draft.Spec = cloneSpec(draft.Spec)
		definition.Draft = &draft
	}
	definition.WorkspaceID = workspaceID
	definition.Tags = map[string]string{}
	definition.Releases = []Release{}
	releases, err := q.Query(ctx, `SELECT version,spec,digest,published_at,notes FROM workflow_stage_releases WHERE workspace_id=$1 AND name=$2 ORDER BY published_at DESC,version DESC`, workspaceID, definition.Name)
	if err != nil {
		return Definition{}, err
	}
	defer releases.Close()
	for releases.Next() {
		var release Release
		var spec []byte
		if err = releases.Scan(&release.Version, &spec, &release.Digest, &release.PublishedAt, &release.Notes); err != nil {
			return Definition{}, err
		}
		if err = json.Unmarshal(spec, &release.Spec); err != nil {
			return Definition{}, err
		}
		release.Spec = cloneSpec(release.Spec)
		definition.Releases = append(definition.Releases, release)
	}
	if err = releases.Err(); err != nil {
		return Definition{}, err
	}
	tags, err := q.Query(ctx, `SELECT tag,version FROM workflow_stage_tags WHERE workspace_id=$1 AND name=$2`, workspaceID, definition.Name)
	if err != nil {
		return Definition{}, err
	}
	defer tags.Close()
	for tags.Next() {
		var tag, version string
		if err = tags.Scan(&tag, &version); err != nil {
			return Definition{}, err
		}
		definition.Tags[tag] = version
	}
	if err = tags.Err(); err != nil {
		return Definition{}, err
	}
	return definition, nil
}
func isUnique(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

var _ Service = (*PostgresRepository)(nil)
