package flowregistry

import (
	"context"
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

// PostgresRepository is the Flow Registry's sole production persistence
// authority. Registry/NewMemory is intentionally retained only for unit tests.
type PostgresRepository struct{ pool *pgxpool.Pool }

func NewPostgresRepository(pool *pgxpool.Pool) (*PostgresRepository, error) {
	if pool == nil {
		return nil, ErrInvalid
	}
	return &PostgresRepository{pool: pool}, nil
}
func (r *PostgresRepository) List(ctx context.Context, workspaceID string) ([]Definition, error) {
	return r.listDefinitions(ctx, workspaceID, false)
}

func (r *PostgresRepository) ListPublished(ctx context.Context, workspaceID string) ([]Definition, error) {
	return r.listDefinitions(ctx, workspaceID, true)
}

func (r *PostgresRepository) listDefinitions(ctx context.Context, workspaceID string, publishedOnly bool) ([]Definition, error) {
	if r == nil || r.pool == nil || strings.TrimSpace(workspaceID) == "" {
		return nil, ErrInvalid
	}
	query := `SELECT workspace_id,name FROM workflow_flow_definitions WHERE workspace_id=$1 OR scope='public' ORDER BY name,workspace_id`
	load := r.loadDefinition
	if publishedOnly {
		query = `SELECT workspace_id,name FROM workflow_flow_definitions d WHERE (workspace_id=$1 OR scope='public') AND EXISTS (SELECT 1 FROM workflow_flow_releases r WHERE r.workspace_id=d.workspace_id AND r.name=d.name) ORDER BY name,workspace_id`
		load = r.loadPublishedDefinition
	}
	rows, err := r.pool.Query(ctx, query, workspaceID)
	if err != nil {
		return nil, err
	}
	keys, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Definition, error) {
		var definition Definition
		err := row.Scan(&definition.WorkspaceID, &definition.Name)
		return definition, err
	})
	if err != nil {
		return nil, err
	}
	values := make([]Definition, 0, len(keys))
	for _, key := range keys {
		value, err := load(ctx, r.pool, key.WorkspaceID, key.Name)
		if err != nil {
			return nil, err
		}
		if visible, ok := visibleDefinition(value, workspaceID); ok {
			values = append(values, visible)
		}
	}
	return values, nil
}
func (r *PostgresRepository) Get(ctx context.Context, workspaceID, name string) (Definition, error) {
	return r.getVisible(ctx, workspaceID, name, false)
}
func (r *PostgresRepository) GetPublished(ctx context.Context, workspaceID, name string) (Definition, error) {
	return r.getVisible(ctx, workspaceID, name, true)
}

func (r *PostgresRepository) SaveDraft(ctx context.Context, request SaveDraftRequest) (Definition, error) {
	request.Spec = NormalizeSpec(request.Spec)
	if r == nil || r.pool == nil || request.WorkspaceID == "" || !namePattern.MatchString(request.Name) || !validDraftSpec(request.Spec) || !validScope(request.Scope) || (request.SuggestedVersion != "" && !versioned.ValidSemVer(request.SuggestedVersion)) {
		return Definition{}, ErrInvalid
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return Definition{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	definition, err := r.SaveDraftTx(ctx, tx, request)
	if err != nil {
		return Definition{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Definition{}, err
	}
	return definition, nil
}

// SaveDraftTx 在资产编写用例拥有的事务中执行草稿 CAS；不提交事务。
// 修订匹配时返回新的草稿定义；任何错误都要求调用者回滚整项用例，避免保留占位定义。
func (r *PostgresRepository) SaveDraftTx(ctx context.Context, tx pgx.Tx, request SaveDraftRequest) (Definition, error) {
	request.Spec = NormalizeSpec(request.Spec)
	if r == nil || tx == nil || request.WorkspaceID == "" || !namePattern.MatchString(request.Name) || !validDraftSpec(request.Spec) || !validScope(request.Scope) || (request.SuggestedVersion != "" && !versioned.ValidSemVer(request.SuggestedVersion)) {
		return Definition{}, ErrInvalid
	}
	if err := authorizeWrite(ctx, request.WorkspaceID); err != nil {
		return Definition{}, err
	}
	_, err := tx.Exec(ctx, `INSERT INTO workflow_flow_definitions(workspace_id,name,created_by,created_at) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, request.WorkspaceID, request.Name, auditActor(ctx), time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return Definition{}, err
	}
	var raw []byte
	if err = tx.QueryRow(ctx, `SELECT draft FROM workflow_flow_definitions WHERE workspace_id=$1 AND name=$2 FOR UPDATE`, request.WorkspaceID, request.Name).Scan(&raw); err != nil {
		return Definition{}, err
	}
	state := versioned.State[Spec]{}
	if len(raw) > 0 {
		var draft Draft
		if err = json.Unmarshal(raw, &draft); err != nil {
			return Definition{}, fmt.Errorf("decode flow draft: %w", err)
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
	if _, err = tx.Exec(ctx, `UPDATE workflow_flow_definitions SET draft=$3,scope=COALESCE(NULLIF($4,''),scope),updated_by=$5,updated_at=$6 WHERE workspace_id=$1 AND name=$2`, request.WorkspaceID, request.Name, raw, request.Scope, auditActor(ctx), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return Definition{}, err
	}
	definition, err := r.loadDefinition(ctx, tx, request.WorkspaceID, request.Name)
	if err != nil || !request.SaveCurrent {
		return definition, err
	}
	return persistCurrent(ctx, tx, request, definition)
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
	if err = tx.QueryRow(ctx, `SELECT draft,created_by FROM workflow_flow_definitions WHERE workspace_id=$1 AND name=$2 FOR UPDATE`, workspaceID, name).Scan(&raw, &createdBy); errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if len(raw) == 0 {
		return ErrNotFound
	}
	var draft Draft
	if err = json.Unmarshal(raw, &draft); err != nil {
		return err
	}
	var releases int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM workflow_flow_releases WHERE workspace_id=$1 AND name=$2`, workspaceID, name).Scan(&releases); err != nil {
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
		_, err = tx.Exec(ctx, `DELETE FROM workflow_flow_definitions WHERE workspace_id=$1 AND name=$2`, workspaceID, name)
	} else {
		_, err = tx.Exec(ctx, `UPDATE workflow_flow_definitions SET draft=NULL,updated_by=$3,updated_at=$4 WHERE workspace_id=$1 AND name=$2`, workspaceID, name, auditActor(ctx), time.Now().UTC().Format(time.RFC3339Nano))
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
	err = tx.QueryRow(ctx, `SELECT draft,tag_revision FROM workflow_flow_definitions WHERE workspace_id=$1 AND name=$2 FOR UPDATE`, request.WorkspaceID, request.Name).Scan(&raw, &tagRevision)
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
	if !validFlowSpec(draft.Spec) {
		return Definition{}, ErrInvalid
	}
	state, violation, err := versionEngine(time.Now).Publish(versioned.State[Spec]{Draft: &draft, Tags: map[string]string{}, TagRevision: tagRevision}, versioned.PublishRequest{ExpectedRevision: request.ExpectedRevision, ExpectedTagRevision: request.ExpectedTagRevision, Version: request.Version, Notes: request.Notes, UpdateLatest: request.UpdateLatest})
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
	_, err = tx.Exec(ctx, `INSERT INTO workflow_flow_releases(workspace_id,name,version,spec,digest,published_at,notes) VALUES($1,$2,$3,$4,$5,$6,$7)`, request.WorkspaceID, request.Name, release.Version, spec, release.Digest, release.PublishedAt, release.Notes)
	if isUnique(err) {
		return Definition{}, ErrVersionExists
	}
	if err != nil {
		return Definition{}, err
	}
	if request.UpdateLatest {
		if _, err = tx.Exec(ctx, `INSERT INTO workflow_flow_tags(workspace_id,name,tag,version) VALUES($1,$2,'latest',$3) ON CONFLICT(workspace_id,name,tag) DO UPDATE SET version=EXCLUDED.version`, request.WorkspaceID, request.Name, request.Version); err != nil {
			return Definition{}, err
		}
		_, err = tx.Exec(ctx, `UPDATE workflow_flow_definitions SET draft=NULL,tag_revision=$3 WHERE workspace_id=$1 AND name=$2`, request.WorkspaceID, request.Name, state.TagRevision)
	} else {
		_, err = tx.Exec(ctx, `UPDATE workflow_flow_definitions SET draft=NULL WHERE workspace_id=$1 AND name=$2`, request.WorkspaceID, request.Name)
	}
	if err != nil {
		return Definition{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE workflow_flow_definitions SET updated_by=$3,updated_at=$4 WHERE workspace_id=$1 AND name=$2`, request.WorkspaceID, request.Name, auditActor(ctx), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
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
	err = tx.QueryRow(ctx, `SELECT tag_revision FROM workflow_flow_definitions WHERE workspace_id=$1 AND name=$2 FOR UPDATE`, request.WorkspaceID, request.Name).Scan(&tagRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		return Definition{}, ErrNotFound
	}
	if err != nil {
		return Definition{}, err
	}
	var found bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workflow_flow_releases WHERE workspace_id=$1 AND name=$2 AND version=$3)`, request.WorkspaceID, request.Name, request.Version).Scan(&found); err != nil {
		return Definition{}, err
	}
	releases := []Release(nil)
	if found {
		releases = []Release{{Version: request.Version}}
	}
	state, violation := versionEngine(time.Now).MoveTag(versioned.State[Spec]{Releases: releases, Tags: map[string]string{}, TagRevision: tagRevision}, versioned.MoveTagRequest{Tag: request.Tag, Version: request.Version, ExpectedTagRevision: request.ExpectedTagRevision})
	if violation != versioned.ViolationNone {
		return Definition{}, versionError(violation)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO workflow_flow_tags(workspace_id,name,tag,version) VALUES($1,$2,$3,$4) ON CONFLICT(workspace_id,name,tag) DO UPDATE SET version=EXCLUDED.version`, request.WorkspaceID, request.Name, request.Tag, request.Version); err != nil {
		return Definition{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE workflow_flow_definitions SET tag_revision=$3 WHERE workspace_id=$1 AND name=$2`, request.WorkspaceID, request.Name, state.TagRevision); err != nil {
		return Definition{}, err
	}
	if _, err = tx.Exec(ctx, `UPDATE workflow_flow_definitions SET updated_by=$3,updated_at=$4 WHERE workspace_id=$1 AND name=$2`, request.WorkspaceID, request.Name, auditActor(ctx), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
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

type flowQuery interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

func (r *PostgresRepository) loadDefinition(ctx context.Context, q flowQuery, workspaceID, name string) (Definition, error) {
	return r.scanDefinition(ctx, q, workspaceID, q.QueryRow(ctx, `SELECT name,draft,tag_revision,scope,created_by,updated_by,created_at,updated_at FROM workflow_flow_definitions WHERE workspace_id=$1 AND name=$2`, workspaceID, name))
}

// Select a NULL draft at the storage boundary: clearing Draft after decoding
// would still let an unrelated obsolete draft break published reads.
func (r *PostgresRepository) loadPublishedDefinition(ctx context.Context, q flowQuery, workspaceID, name string) (Definition, error) {
	return r.scanDefinition(ctx, q, workspaceID, q.QueryRow(ctx, `SELECT name,NULL::jsonb,tag_revision,scope,created_by,updated_by,created_at,updated_at FROM workflow_flow_definitions d WHERE workspace_id=$1 AND name=$2 AND EXISTS (SELECT 1 FROM workflow_flow_releases r WHERE r.workspace_id=d.workspace_id AND r.name=d.name)`, workspaceID, name))
}

func (r *PostgresRepository) scanDefinition(ctx context.Context, q flowQuery, workspaceID string, row interface{ Scan(...any) error }) (Definition, error) {
	var value Definition
	var raw []byte
	if err := row.Scan(&value.Name, &raw, &value.TagRevision, &value.Scope, &value.CreatedBy, &value.UpdatedBy, &value.CreatedAt, &value.UpdatedAt); errors.Is(err, pgx.ErrNoRows) {
		return Definition{}, ErrNotFound
	} else if err != nil {
		return Definition{}, err
	}
	value.WorkspaceID, value.Tags, value.Releases = workspaceID, map[string]string{}, []Release{}
	if len(raw) > 0 {
		var draft Draft
		if err := json.Unmarshal(raw, &draft); err != nil {
			return Definition{}, err
		}
		draft.Spec = cloneSpec(draft.Spec)
		value.Draft = &draft
	}
	releases, err := q.Query(ctx, `SELECT version,spec,digest,published_at,notes FROM workflow_flow_releases WHERE workspace_id=$1 AND name=$2 ORDER BY published_at DESC,version DESC`, workspaceID, value.Name)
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
		value.Releases = append(value.Releases, release)
	}
	if err = releases.Err(); err != nil {
		return Definition{}, err
	}
	tags, err := q.Query(ctx, `SELECT tag,version FROM workflow_flow_tags WHERE workspace_id=$1 AND name=$2`, workspaceID, value.Name)
	if err != nil {
		return Definition{}, err
	}
	defer tags.Close()
	for tags.Next() {
		var tag, version string
		if err = tags.Scan(&tag, &version); err != nil {
			return Definition{}, err
		}
		value.Tags[tag] = version
	}
	if err = tags.Err(); err != nil {
		return Definition{}, err
	}
	return value, nil
}
func isUnique(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

var _ Service = (*PostgresRepository)(nil)
