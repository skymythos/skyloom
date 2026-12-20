package flowregistry

import (
	"context"
	"errors"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/versioned"
	"github.com/jackc/pgx/v5"
)

// DeleteRequest 同时校验编辑内容和当前引用，防止陈旧页面删除已更新的资源。
type DeleteRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	Name             string `json:"name"`
	ExpectedDraftRev uint64 `json:"expectedDraftRevision"`
	ExpectedTagRev   uint64 `json:"expectedTagRevision"`
}

func validScope(scope Scope) bool {
	return scope == "" || scope == ScopeWorkspace || scope == ScopePublic
}

func currentState(state versioned.State[Spec], now time.Time) (versioned.State[Spec], error) {
	if state.Draft == nil || !validFlowSpec(state.Draft.Spec) {
		return state, nil
	}
	digest, err := specDigest(state.Draft.Spec)
	if err != nil {
		return state, err
	}
	version := "0.0.0-save.h" + digest
	found := false
	for _, release := range state.Releases {
		if release.Version == version {
			found = true
			break
		}
	}
	if !found {
		state.Releases = append(state.Releases, Release{Version: version, Spec: cloneSpec(state.Draft.Spec), Digest: digest, PublishedAt: now.UTC().Format(time.RFC3339), Notes: "保存内容快照"})
	}
	if state.Tags == nil {
		state.Tags = map[string]string{}
	}
	state.Tags["latest"] = version
	state.TagRevision++
	return state, nil
}

func (r *Registry) Delete(ctx context.Context, request DeleteRequest) error {
	if r == nil || request.WorkspaceID == "" || request.Name == "" {
		return ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.workspaces[request.WorkspaceID][request.Name]
	if entry == nil {
		return ErrNotFound
	}
	if err := authorizeDelete(ctx, request.WorkspaceID, entry.CreatedBy); err != nil {
		return err
	}
	revision := uint64(0)
	if entry.Draft != nil {
		revision = entry.Draft.Revision
	}
	if revision != request.ExpectedDraftRev || entry.TagRevision != request.ExpectedTagRev {
		return ErrRevisionConflict
	}
	delete(r.workspaces[request.WorkspaceID], request.Name)
	return r.flushLocked()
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
	if err = checkDeleteRevision(ctx, tx, request); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM workflow_flow_tags WHERE workspace_id=$1 AND name=$2`, request.WorkspaceID, request.Name); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM workflow_flow_definitions WHERE workspace_id=$1 AND name=$2`, request.WorkspaceID, request.Name); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func checkDeleteRevision(ctx context.Context, tx pgx.Tx, request DeleteRequest) error {
	var revision, tagRevision uint64
	var createdBy string
	err := tx.QueryRow(ctx, `SELECT COALESCE((draft->>'revision')::bigint,0),tag_revision,created_by FROM workflow_flow_definitions WHERE workspace_id=$1 AND name=$2 FOR UPDATE`, request.WorkspaceID, request.Name).Scan(&revision, &tagRevision, &createdBy)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := authorizeDelete(ctx, request.WorkspaceID, createdBy); err != nil {
		return err
	}
	if revision != request.ExpectedDraftRev || tagRevision != request.ExpectedTagRev {
		return ErrRevisionConflict
	}
	return nil
}

func persistCurrent(ctx context.Context, tx pgx.Tx, request SaveDraftRequest, definition Definition) (Definition, error) {
	now := time.Now()
	state, err := currentState(versionState(&definition), now)
	if err != nil {
		return Definition{}, err
	}
	applyVersionState(&definition, state)
	if !validFlowSpec(state.Draft.Spec) {
		return definition, nil
	}
	digest, err := specDigest(state.Draft.Spec)
	if err != nil {
		return Definition{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO workflow_flow_releases(workspace_id,name,version,spec,digest,published_at,notes) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, request.WorkspaceID, request.Name, state.Tags["latest"], state.Draft.Spec, digest, now.UTC().Format(time.RFC3339), "保存内容快照")
	if err != nil {
		return Definition{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO workflow_flow_tags(workspace_id,name,tag,version) VALUES($1,$2,'latest',$3) ON CONFLICT(workspace_id,name,tag) DO UPDATE SET version=EXCLUDED.version`, request.WorkspaceID, request.Name, state.Tags["latest"])
	if err != nil {
		return Definition{}, err
	}
	_, err = tx.Exec(ctx, `UPDATE workflow_flow_definitions SET tag_revision=$3 WHERE workspace_id=$1 AND name=$2`, request.WorkspaceID, request.Name, state.TagRevision)
	return definition, err
}
