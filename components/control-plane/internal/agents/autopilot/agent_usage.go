package autopilot

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/jackc/pgx/v5"
)

var ErrAgentInUse = errors.New("managed agent is in use")

type AgentUsage struct {
	DefinitionID string `json:"definitionId,omitempty"`
	Revision     uint64 `json:"revision,omitempty"`
	NodeID       string `json:"nodeId,omitempty"`
	AgentVersion uint64 `json:"agentVersion"`
	Kind         string `json:"kind"`
	RunID        string `json:"runId,omitempty"`
	SessionID    string `json:"sessionId,omitempty"`
}

func (s *Service) ListAgentUsage(ctx context.Context, p iam.Principal, workspaceID, agentID string, version int) ([]AgentUsage, error) {
	if strings.TrimSpace(agentID) == "" || version < 0 {
		return nil, ErrInvalid
	}
	if err := s.requireAgentAccess(p, workspaceID, true); err != nil {
		return nil, err
	}
	if _, err := s.Store.GetAgent(ctx, workspaceID, agentID); err != nil {
		return nil, err
	}
	if err := s.refreshMemorySessionUsage(ctx, workspaceID, agentID); err != nil {
		return nil, err
	}
	usage, err := s.Store.listAgentUsage(ctx, workspaceID, agentID)
	if err != nil {
		return nil, err
	}
	if version > 0 {
		usage = slices.DeleteFunc(usage, func(item AgentUsage) bool { return item.AgentVersion != uint64(max(version, 0)) })
	}
	return usage, nil
}

func (s PostgresStore) DeleteAgent(ctx context.Context, workspaceID, agentID string, deletedAt time.Time) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	scoped := PostgresStore{query: tx}
	if err := scoped.lockActiveAgent(ctx, workspaceID, agentID, true); err != nil {
		return err
	}
	usage, err := scoped.listAgentUsage(ctx, workspaceID, agentID)
	if err != nil {
		return err
	}
	if len(usage) > 0 {
		return ErrAgentInUse
	}
	if err := scoped.deleteAgentLocked(ctx, workspaceID, agentID, deletedAt); err != nil {
		return err
	}
	if err := scoped.RevokeAgentIMConnections(ctx, workspaceID, agentID, deletedAt); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s PostgresStore) lockActiveAgent(ctx context.Context, workspaceID, agentID string, exclusive bool) error {
	sql := `SELECT 1 FROM autopilot_managed_agents WHERE workspace_id=$1 AND id=$2 AND deleted_at IS NULL`
	if exclusive {
		sql += " FOR UPDATE"
	} else {
		sql += " FOR KEY SHARE"
	}
	var one int
	err := s.query.QueryRow(ctx, sql, workspaceID, agentID).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (s PostgresStore) lockAgentAndCheckBinding(ctx context.Context, workspaceID, agentID string, version int) error {
	if err := s.lockActiveAgent(ctx, workspaceID, agentID, false); err != nil {
		return err
	}
	state, err := s.getReleaseAvailability(ctx, workspaceID, agentID, version)
	if err != nil {
		return err
	}
	if state == ReleaseRevoked || state == ReleaseDraining {
		return ErrReleaseUnavailable
	}
	return nil
}

func (s PostgresStore) listAgentUsage(ctx context.Context, workspaceID, agentID string) ([]AgentUsage, error) {
	var hasAutomation, hasManagedRuns bool
	err := s.query.QueryRow(ctx, `SELECT to_regclass('cowork_dag_definitions') IS NOT NULL, to_regclass('managed_runs') IS NOT NULL`).Scan(&hasAutomation, &hasManagedRuns)
	if err != nil {
		return nil, err
	}
	out := make([]AgentUsage, 0)
	if hasAutomation {
		rows, err := s.query.Query(ctx, agentsservice.ManagedAgentUsageQuery, workspaceID, agentID)
		if err != nil {
			return nil, err
		}
		refs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[agentsservice.ManagedAgentUsage])
		if err != nil {
			return nil, err
		}
		for _, ref := range refs {
			out = append(out, AgentUsage{DefinitionID: ref.DefinitionID, Revision: ref.Revision, NodeID: ref.NodeID, AgentVersion: ref.AgentVersion, Kind: ref.Kind, RunID: ref.RunID})
		}
	}
	query := `SELECT s.agent_version,s.managed_run_id,s.id FROM autopilot_sessions s WHERE s.workspace_id=$1 AND s.agent_id=$2`
	if hasManagedRuns {
		query += ` AND NOT EXISTS (
SELECT 1 FROM managed_runs m WHERE m.workspace_id=s.workspace_id AND m.run_id=s.managed_run_id AND (m.state IN ('completed','failed','canceled') OR (m.state='waiting' AND m.wait_kind IN ('idle_warm','idle_cold'))))`
	}
	rows, err := s.query.Query(ctx, query+` ORDER BY s.id`, workspaceID, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		item := AgentUsage{Kind: "session"}
		if err := rows.Scan(&item.AgentVersion, &item.RunID, &item.SessionID); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *MemoryStore) listAgentUsage(ctx context.Context, workspaceID, agentID string) ([]AgentUsage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listSessionUsageLocked(workspaceID, agentID), nil
}

func (s PostgresStore) listIdleAgentRunIDs(ctx context.Context, workspaceID, agentID string) ([]string, error) {
	var hasManagedRuns bool
	if err := s.query.QueryRow(ctx, `SELECT to_regclass('managed_runs') IS NOT NULL`).Scan(&hasManagedRuns); err != nil {
		return nil, err
	}
	if !hasManagedRuns {
		return nil, nil
	}
	rows, err := s.query.Query(ctx, `
SELECT s.managed_run_id FROM autopilot_sessions s
JOIN managed_runs m ON m.workspace_id=s.workspace_id AND m.run_id=s.managed_run_id
WHERE s.workspace_id=$1 AND s.agent_id=$2 AND m.state='waiting' AND m.wait_kind IN ('idle_warm','idle_cold')
ORDER BY s.id`, workspaceID, agentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if id != "" {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

func (s *MemoryStore) listIdleAgentRunIDs(ctx context.Context, workspaceID, agentID string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var ids []string
	for _, sess := range s.sessions {
		if sess.WorkspaceID != workspaceID || sess.AgentID != agentID {
			continue
		}
		if isIdleSessionStatus(sess.Status) && sess.ManagedRunID != "" {
			ids = append(ids, sess.ManagedRunID)
		}
	}
	return ids, nil
}

func isIdleSessionStatus(status string) bool {
	return status == string(managed.WaitKindIdleWarm) || status == string(managed.WaitKindIdleCold)
}

func (s *MemoryStore) listSessionUsageLocked(workspaceID, agentID string) []AgentUsage {
	out := make([]AgentUsage, 0)
	for _, sess := range s.sessions {
		if sess.WorkspaceID != workspaceID || sess.AgentID != agentID {
			continue
		}
		if managed.RunState(sess.Status).Terminal() || isIdleSessionStatus(sess.Status) {
			continue
		}
		out = append(out, AgentUsage{AgentVersion: uint64(max(sess.AgentVersion, 0)), Kind: "session", RunID: sess.ManagedRunID, SessionID: sess.ID})
	}
	return out
}

func (s *Service) refreshMemorySessionUsage(ctx context.Context, workspaceID, agentID string) error {
	store, ok := s.Store.(*MemoryStore)
	if !ok || s.Orch == nil {
		return nil
	}
	sessions, err := store.ListSessions(ctx, workspaceID, agentID)
	if err != nil {
		return err
	}
	for _, sess := range sessions {
		if managed.RunState(sess.Status).Terminal() || sess.ManagedRunID == "" {
			continue
		}
		run, err := s.Orch.GetRun(ctx, workspaceID, sess.ManagedRunID)
		if err != nil {
			return err
		}
		nextStatus := string(run.State)
		if run.State == managed.StateWaiting && (run.WaitKind == managed.WaitKindIdleWarm || run.WaitKind == managed.WaitKindIdleCold) {
			nextStatus = string(run.WaitKind)
		}
		if nextStatus == sess.Status {
			continue
		}
		store.mu.Lock()
		key := scopedKey(workspaceID, sess.ID)
		if current, exists := store.sessions[key]; exists {
			current.Status = nextStatus
			store.sessions[key] = current
		}
		store.mu.Unlock()
	}
	return nil
}
