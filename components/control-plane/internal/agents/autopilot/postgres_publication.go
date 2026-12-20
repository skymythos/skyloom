package autopilot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

func (s PostgresStore) PublishVersion(ctx context.Context, version ManagedAgentVersion) (ManagedAgentVersion, error) {
	return s.publishRelease(ctx, publicationCommand{}, version)
}

func (s PostgresStore) findPublication(ctx context.Context, cmd publicationCommand) (ManagedAgentVersion, error) {
	var agentID, digest string
	var version int
	err := s.query.QueryRow(ctx, `
SELECT agent_id, version, request_digest
FROM autopilot_managed_agent_publish_receipts
WHERE workspace_id=$1 AND actor_id=$2 AND idempotency_key=$3`,
		cmd.WorkspaceID, cmd.ActorID, cmd.Key).Scan(&agentID, &version, &digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return ManagedAgentVersion{}, ErrNotFound
	}
	if err != nil {
		return ManagedAgentVersion{}, err
	}
	if agentID != cmd.AgentID || digest != cmd.RequestDigest {
		return ManagedAgentVersion{}, ErrIdempotencyKey
	}
	return scanJSONBody[ManagedAgentVersion](s.query.QueryRow(ctx, `
SELECT v.body FROM autopilot_managed_agent_versions v
JOIN autopilot_managed_agents a ON a.workspace_id=v.workspace_id AND a.id=v.agent_id AND a.deleted_at IS NULL
WHERE v.workspace_id=$1 AND v.agent_id=$2 AND v.version=$3`, cmd.WorkspaceID, agentID, version))
}

func (s PostgresStore) publishRelease(ctx context.Context, cmd publicationCommand, version ManagedAgentVersion) (ManagedAgentVersion, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ManagedAgentVersion{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	scoped := PostgresStore{query: tx}
	if cmd.Key != "" {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, cmd.scopeKey()); err != nil {
			return ManagedAgentVersion{}, err
		}
		if known, err := scoped.findPublication(ctx, cmd); !errors.Is(err, ErrNotFound) {
			return known, err
		}
	}
	published, err := scoped.publishVersionLocked(ctx, version)
	if err != nil {
		return ManagedAgentVersion{}, err
	}
	if cmd.Key != "" {
		if _, err := tx.Exec(ctx, `
INSERT INTO autopilot_managed_agent_publish_receipts(workspace_id,actor_id,idempotency_key,request_digest,agent_id,version)
VALUES ($1,$2,$3,$4,$5,$6)`, cmd.WorkspaceID, cmd.ActorID, cmd.Key, cmd.RequestDigest, cmd.AgentID, published.Version); err != nil {
			return ManagedAgentVersion{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return ManagedAgentVersion{}, err
	}
	return published, nil
}

func (s PostgresStore) publishVersionLocked(ctx context.Context, version ManagedAgentVersion) (ManagedAgentVersion, error) {
	draft, err := scanJSONBody[ManagedAgent](s.query.QueryRow(ctx, `SELECT `+agentSelectCol+` FROM autopilot_managed_agents a WHERE a.workspace_id=$1 AND a.id=$2 AND a.deleted_at IS NULL FOR UPDATE`, version.WorkspaceID, version.AgentID))
	if err != nil {
		return ManagedAgentVersion{}, err
	}
	if version.Snapshot.Revision != 0 && draft.Revision != version.Snapshot.Revision {
		return ManagedAgentVersion{}, ErrConflict
	}
	var latest int
	if err := s.query.QueryRow(ctx, `SELECT COALESCE(MAX(version), 0) FROM autopilot_managed_agent_versions WHERE workspace_id=$1 AND agent_id=$2`,
		version.WorkspaceID, version.AgentID).Scan(&latest); err != nil {
		return ManagedAgentVersion{}, err
	}
	version.Version = latest + 1
	verCopy := version.Version
	version.Snapshot.PublishedVersion = &verCopy
	version.Snapshot.HasDraftChanges = false
	raw, err := json.Marshal(version)
	if err != nil {
		return ManagedAgentVersion{}, err
	}
	if _, err := s.query.Exec(ctx, `INSERT INTO autopilot_managed_agent_versions(workspace_id,agent_id,version,digest,body,published_by,published_at) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		version.WorkspaceID, version.AgentID, version.Version, version.Digest, raw, version.PublishedBy, version.PublishedAt); err != nil {
		return ManagedAgentVersion{}, err
	}
	tag, err := s.query.Exec(ctx, `UPDATE autopilot_managed_agents SET published_version=$3,revision=revision+1,body=body||jsonb_build_object('publishedVersion',$3::int,'hasDraftChanges',false,'updatedAt',$4::timestamptz),updated_at=$4 WHERE workspace_id=$1 AND id=$2 AND deleted_at IS NULL`,
		version.WorkspaceID, version.AgentID, version.Version, version.PublishedAt)
	if err != nil {
		return ManagedAgentVersion{}, err
	}
	if tag.RowsAffected() != 1 {
		return ManagedAgentVersion{}, fmt.Errorf("%w: draft changed during publication", ErrConflict)
	}
	return version, nil
}

func (s PostgresStore) listPublishedAgents(ctx context.Context, workspaceID, search string, after publishedCursor, limit int) ([]publishedAgentCandidate, error) {
	rows, err := s.query.Query(ctx, `
SELECT jsonb_build_object(
   'agentId',v.agent_id, 'version',v.version,
   'name',COALESCE(v.body->'snapshot'->>'name',''),
   'publishedBy',v.published_by, 'validationSpec',(v.body->'executionSpec')-'instructions'-'mcpBindings',
   'environmentId',COALESCE(v.body->'snapshot'->>'environmentId',''),
   'executionDigest',COALESCE(v.body->>'executionDigest',''),
   'compatibility',CASE WHEN v.body->>'automationAvailable'='true' AND v.body ? 'executionSpec'
                       AND COALESCE(st.availability,'available')='available' THEN 'available' ELSE 'unavailable' END,
   'reason',CASE st.availability WHEN 'draining' THEN 'version_closed_to_new_bindings' WHEN 'revoked' THEN 'version_revoked' ELSE '' END)
FROM autopilot_managed_agent_versions v
JOIN autopilot_managed_agents a ON a.workspace_id=v.workspace_id AND a.id=v.agent_id AND a.deleted_at IS NULL
LEFT JOIN autopilot_managed_agent_release_availability st ON st.workspace_id=v.workspace_id AND st.agent_id=v.agent_id AND st.version=v.version
WHERE v.workspace_id=$1 AND (v.agent_id COLLATE "C">$2 OR v.agent_id=$2 AND v.version<$3)
  AND ($4='' OR strpos(lower(COALESCE(v.body->'snapshot'->>'name','')),$4)>0)
ORDER BY v.agent_id COLLATE "C",v.version DESC
LIMIT $5`, workspaceID, after.AgentID, after.Version, search, limit)
	if err != nil {
		return nil, err
	}
	return listJSONBodies[publishedAgentCandidate](rows)
}
