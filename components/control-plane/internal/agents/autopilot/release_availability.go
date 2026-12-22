package autopilot

import (
	"context"
	"errors"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/jackc/pgx/v5"
)

type ReleaseAvailability string

const (
	ReleaseAvailable ReleaseAvailability = "available"
	ReleaseDraining  ReleaseAvailability = "draining"
	ReleaseRevoked   ReleaseAvailability = "revoked"
)

type releaseKey struct {
	workspaceID string
	agentID     string
	version     int
}

func (s *Service) SetReleaseAvailability(ctx context.Context, p iam.Principal, workspaceID, agentID string, version int, availability ReleaseAvailability) error {
	if version < 1 || (availability != ReleaseAvailable && availability != ReleaseDraining && availability != ReleaseRevoked) {
		return ErrInvalid
	}
	if err := s.requireAgentAccess(p, workspaceID, true); err != nil {
		return err
	}
	agent, err := s.Store.GetAgent(ctx, workspaceID, agentID)
	if err != nil {
		return err
	}
	if !iam.CanMaintainResourceContext(ctx, p, workspaceID, agent.CreatedBy) {
		return ErrForbidden
	}
	return s.Store.setReleaseAvailability(ctx, workspaceID, agentID, version, availability)
}

func (s *Service) requireVersionAvailability(ctx context.Context, workspaceID, agentID string, version int, newBinding bool) error {
	state, err := s.Store.getReleaseAvailability(ctx, workspaceID, agentID, version)
	if err != nil {
		return err
	}
	if state == ReleaseRevoked || state == ReleaseDraining && newBinding {
		return ErrReleaseUnavailable
	}
	return nil
}

func (s *MemoryStore) getReleaseAvailability(ctx context.Context, workspaceID, agentID string, version int) (ReleaseAvailability, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.availability[releaseKey{workspaceID, agentID, version}], nil
}

func (s *MemoryStore) setReleaseAvailability(ctx context.Context, workspaceID, agentID string, version int, availability ReleaseAvailability) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := scopedKey(workspaceID, agentID)
	agent, ok := s.agents[key]
	if !ok || agent.deletedAt != nil || version > len(s.versions[key]) {
		return ErrNotFound
	}
	s.availability[releaseKey{workspaceID, agentID, version}] = availability
	return nil
}

func (s PostgresStore) getReleaseAvailability(ctx context.Context, workspaceID, agentID string, version int) (ReleaseAvailability, error) {
	var state ReleaseAvailability
	err := s.query.QueryRow(ctx, `
SELECT availability FROM autopilot_managed_agent_release_availability
WHERE workspace_id=$1 AND agent_id=$2 AND version=$3`, workspaceID, agentID, version).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return state, err
}

func (s PostgresStore) setReleaseAvailability(ctx context.Context, workspaceID, agentID string, version int, availability ReleaseAvailability) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	scoped := PostgresStore{query: tx}
	if err := scoped.lockActiveAgent(ctx, workspaceID, agentID, true); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
INSERT INTO autopilot_managed_agent_release_availability(workspace_id,agent_id,version,availability)
SELECT v.workspace_id,v.agent_id,v.version,$4
FROM autopilot_managed_agent_versions v
JOIN autopilot_managed_agents a ON a.workspace_id=v.workspace_id AND a.id=v.agent_id AND a.deleted_at IS NULL
WHERE v.workspace_id=$1 AND v.agent_id=$2 AND v.version=$3
ON CONFLICT(workspace_id,agent_id,version) DO UPDATE SET availability=EXCLUDED.availability`, workspaceID, agentID, version, availability)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
