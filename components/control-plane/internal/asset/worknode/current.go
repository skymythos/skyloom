package stageregistry

import (
	"context"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/versioned"
	"github.com/jackc/pgx/v5"
)

func validScope(scope Scope) bool {
	return scope == "" || scope == ScopeWorkspace || scope == ScopePublic
}

func currentState(state versioned.State[Spec], now time.Time) (versioned.State[Spec], error) {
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

func persistCurrent(ctx context.Context, tx pgx.Tx, request SaveDraftRequest, definition Definition) (Definition, error) {
	now := time.Now()
	state, err := currentState(versionState(&definition), now)
	if err != nil {
		return Definition{}, err
	}
	applyVersionState(&definition, state)
	digest, err := specDigest(state.Draft.Spec)
	if err != nil {
		return Definition{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO workflow_stage_releases(workspace_id,name,version,spec,digest,published_at,notes) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING`, request.WorkspaceID, request.Name, state.Tags["latest"], state.Draft.Spec, digest, now.UTC().Format(time.RFC3339), "保存内容快照")
	if err != nil {
		return Definition{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO workflow_stage_tags(workspace_id,name,tag,version) VALUES($1,$2,'latest',$3) ON CONFLICT(workspace_id,name,tag) DO UPDATE SET version=EXCLUDED.version`, request.WorkspaceID, request.Name, state.Tags["latest"])
	if err != nil {
		return Definition{}, err
	}
	_, err = tx.Exec(ctx, `UPDATE workflow_stage_definitions SET tag_revision=$3 WHERE workspace_id=$1 AND name=$2`, request.WorkspaceID, request.Name, state.TagRevision)
	return definition, err
}
