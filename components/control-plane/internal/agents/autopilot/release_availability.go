package autopilot

import (
	"context"
	"errors"
	"fmt"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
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

func (s *Service) validateDraftMCPCredentialModes(ctx context.Context, p iam.Principal, agent ManagedAgent) error {
	if s.ResolvePublishedCapability == nil {
		return nil
	}
	for _, binding := range agent.MCPBindings {
		mode := effectiveMCPCredentialMode(binding.CredentialMode)
		ref, err := s.publishedMCPRef(ctx, p, binding)
		if err != nil {
			continue
		}
		resolved, err := s.resolveExactPublishedMCP(ctx, p, agent.WorkspaceID, ref)
		if err != nil {
			continue
		}
		if requiresBotMCPCredentialMode(resolved) && mode != CredentialModeBot {
			return fmt.Errorf("%w: mcp %s requires bot credential mode", ErrInvalid, binding.MCPID)
		}
		if mode == CredentialModeWorkspace && requiresOBOMCPCredentialMode(resolved) {
			return fmt.Errorf("%w: mcp %s requires obo credential mode", ErrInvalid, binding.MCPID)
		}
	}
	return nil
}

func (s *Service) requireAgentLarkBotConnection(ctx context.Context, workspaceID, agentID, preferredProvider string) (IMConnection, error) {
	if s == nil || s.Store == nil {
		return IMConnection{}, ErrUnavailable
	}
	preferred := strings.ToLower(strings.TrimSpace(preferredProvider))
	if preferred == "feishu" || preferred == "lark" {
		if conn, err := s.Store.GetIMConnectionByAgentProvider(ctx, workspaceID, agentID, preferred); err == nil && isUsableLarkBotConnection(conn, workspaceID, agentID) {
			return conn, nil
		}
	}
	for _, provider := range []string{"feishu", "lark"} {
		if conn, err := s.Store.GetIMConnectionByAgentProvider(ctx, workspaceID, agentID, provider); err == nil && isUsableLarkBotConnection(conn, workspaceID, agentID) {
			return conn, nil
		}
	}
	return IMConnection{}, ErrBotIMBindingRequired
}

func (s *Service) LoadUsableLarkBotConnection(ctx context.Context, workspaceID, agentID, connectionID string) (IMConnection, error) {
	if s == nil || s.Store == nil {
		return IMConnection{}, ErrUnavailable
	}
	if id := strings.TrimSpace(connectionID); id != "" {
		conn, err := s.Store.GetIMConnection(ctx, id)
		if err != nil || !isUsableLarkBotConnection(conn, workspaceID, agentID) {
			return IMConnection{}, ErrBotIMBindingRequired
		}
		return conn, nil
	}
	return s.requireAgentLarkBotConnection(ctx, workspaceID, agentID, "")
}

func (s *Service) prepareSessionBotMCPContext(ctx context.Context, workspaceID string, bindings []MCPBinding) (context.Context, *larkBotCallScope, error) {
	for _, b := range bindings {
		if b.CredentialMode != CredentialModeBot {
			continue
		}
		info, _ := sessionBotContextFromContext(ctx)
		opt, hasOpt := GroupExecutionOptionsFromContext(ctx)
		agentID := strings.TrimSpace(info.agentID)
		if agentID == "" {
			return ctx, nil, ErrBotIMBindingRequired
		}
		preferredProvider := strings.TrimSpace(info.channel)
		if preferredProvider == "" && hasOpt {
			preferredProvider = strings.TrimSpace(opt.ExternalProvider)
		}
		conn, err := s.requireAgentLarkBotConnection(ctx, workspaceID, agentID, preferredProvider)
		if err != nil {
			return ctx, nil, err
		}
		boundChatID := resolveBoundChatID(info, opt, hasOpt)
		purpose := api.FormatLarkAgentBotPurpose(agentID, conn.ID, boundChatID)
		if purpose == "" {
			return ctx, nil, ErrBotIMBindingRequired
		}
		scope := &larkBotCallScope{purpose: purpose, caller: buildLarkCallerIdentity(info, opt, hasOpt)}
		return mcpgateway.WithBindingPurpose(ctx, purpose), scope, nil
	}
	return ctx, nil, nil
}

func (s *Service) checkSessionReleaseUsage(ctx context.Context, sess Session, actorID string) error {
	if err := s.requireVersionAvailability(ctx, sess.WorkspaceID, sess.AgentID, sess.AgentVersion, false); err != nil {
		return err
	}
	release, err := s.Store.GetVersion(ctx, sess.WorkspaceID, sess.AgentID, sess.AgentVersion)
	if err != nil || release.ExecutionSpec == nil {
		return err
	}
	if err := s.checkPublisherAuthority(ctx, release.WorkspaceID, release.PublishedBy); err != nil {
		return err
	}
	if _, err := s.resolveReleaseResources(ctx, release.WorkspaceID, *release.ExecutionSpec); err != nil {
		return err
	}
	return s.verifySessionReleaseAssets(ctx, sess, release, actorID)
}

func (s *Service) verifySessionReleaseAssets(ctx context.Context, sess Session, release ManagedAgentVersion, actorID string) error {
	if len(release.ExecutionSpec.Capabilities) == 0 && len(release.ExecutionSpec.MCPBindings) == 0 {
		return nil
	}
	caller, err := sessionReleasePrincipal(ctx, release.WorkspaceID, actorID)
	if err != nil {
		return err
	}
	if err := s.verifySkillLocks(ctx, caller, release.WorkspaceID, release.ExecutionSpec.Capabilities); err != nil {
		return err
	}
	bindings, err := s.verifyMCPLocks(ctx, caller, release, release.ExecutionSpec.MCPBindings)
	if err != nil {
		return err
	}
	return s.checkSessionAuthorizedMCP(ctx, caller, sess, release, actorID, bindings)
}

func (s *Service) checkSessionAuthorizedMCP(ctx context.Context, caller iam.Principal, sess Session, release ManagedAgentVersion, actorID string, bindings []MCPBinding) error {
	if len(bindings) == 0 || s.ResolveAuthorizedSessionMCP == nil {
		return nil
	}
	ctx = withSessionBotContext(ctx, sessionBotContext{
		agentID:  sess.AgentID,
		channel:  sess.Channel,
		actorID:  actorID,
		callerID: sess.CallerID,
	})
	ctx, botScope, err := s.prepareSessionBotMCPContext(ctx, release.WorkspaceID, bindings)
	if err != nil {
		return err
	}
	if botScope != nil {
		ctx = withLarkCallerScope(ctx, botScope)
	}
	_, _, err = s.ResolveAuthorizedSessionMCP(ctx, caller, release.WorkspaceID, release.ExecutionSpec.EnvironmentID, sess.ID, bindings)
	return err
}
