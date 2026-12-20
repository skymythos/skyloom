package workspaceagent

import (
	"context"
	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	"github.com/jackc/pgx/v5"
	"slices"
	"time"
)

// deleteProjectControlIndexes 仅清理明确属于此用户项目的控制面索引；不接触远端Git或其他项目。
func deleteProjectControlIndexes(ctx context.Context, tx pgx.Tx, s projectMutationScope) error {
	statements := []string{
		`DELETE FROM workspace_agent_runner_dispatch_decisions WHERE scope_key IN (SELECT scope_key FROM workspace_agent_project_dispatch_authorities WHERE document->>'userId'=$1 AND document->>'workspaceId'=$2 AND document->>'projectId'=$3)`,
		`DELETE FROM workspace_agent_runner_dispatch_registrations WHERE scope_key IN (SELECT scope_key FROM workspace_agent_project_dispatch_authorities WHERE document->>'userId'=$1 AND document->>'workspaceId'=$2 AND document->>'projectId'=$3)`,
		`DELETE FROM workspace_agent_project_dispatch_authorities WHERE document->>'userId'=$1 AND document->>'workspaceId'=$2 AND document->>'projectId'=$3`,
		`DELETE FROM workspace_agent_project_work_items WHERE operation_id IN (SELECT id FROM workspace_agent_project_dispatches WHERE document->'operation'->>'userId'=$1 AND document->'operation'->>'workspaceId'=$2 AND document->'operation'->>'projectId'=$3)`,
		`DELETE FROM workspace_agent_project_dispatch_events WHERE scope->>1=$1 AND scope->>2=$2 AND scope->>3=$3`,
		`DELETE FROM workspace_agent_project_dispatch_fairness WHERE scope->>1=$1 AND scope->>2=$2 AND scope->>3=$3`,
		`DELETE FROM workspace_agent_project_dispatches WHERE document->'operation'->>'userId'=$1 AND document->'operation'->>'workspaceId'=$2 AND document->'operation'->>'projectId'=$3`,
		`DELETE FROM workspace_agent_project_workbenches WHERE target->>'UserID'=$1 AND target->'Scope'->>'workspaceId'=$2 AND target->'Scope'->>'projectId'=$3`,
		`DELETE FROM workspace_agent_repository_clone_jobs WHERE user_id::text=$1 AND workspace_id=$2 AND project_id=$3`,
	}
	for _, statement := range statements {
		if _, err := tx.Exec(ctx, statement, s.User, s.Workspace, s.Project); err != nil {
			return err
		}
	}
	return nil
}

func deleteProjectSourceBindings(ctx context.Context, tx pgx.Tx, s projectMutationScope, conversations []string) error {
	var installed bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('execution_environment_bindings') IS NOT NULL`).Scan(&installed); err != nil {
		return err
	}
	if !installed {
		return nil
	}
	ids := append([]string(nil), conversations...)
	slices.Sort(ids)
	for _, id := range ids {
		if err := environment.LockConversationBinding(ctx, tx, s.User, s.Workspace, id); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `DELETE FROM execution_environment_bindings WHERE owner_user_id=$1 AND workspace_id=$2 AND ((resource_kind='project' AND resource_id=$3) OR (resource_kind='conversation' AND resource_id=ANY($4::text[])))`, s.User, s.Workspace, s.Project, conversations)
	return err
}

func checkAndCancelConversationWorkTx(ctx context.Context, tx pgx.Tx, conversationID string, now time.Time) error {
	queueControlsInstalled, err := pgTableInstalled(ctx, tx, "workspace_chat_queue_controls")
	if err != nil {
		return err
	}
	authWaitsInstalled, err := pgTableInstalled(ctx, tx, "chat_authorization_waits")
	if err != nil {
		return err
	}
	active, err := hasActiveConversationWorkTx(ctx, tx, conversationID, queueControlsInstalled, authWaitsInstalled)
	if err != nil {
		return err
	}
	if active {
		return ErrTurnActive
	}
	if err = cancelPendingConversationWorkTx(ctx, tx, conversationID, now, authWaitsInstalled); err != nil {
		return err
	}
	return checkActiveRoleAgentSessionsTx(ctx, tx, conversationID)
}

func pgTableInstalled(ctx context.Context, tx pgx.Tx, tableName string) (bool, error) {
	var installed bool
	err := tx.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, tableName).Scan(&installed)
	return installed, err
}

func hasActiveConversationWorkTx(ctx context.Context, tx pgx.Tx, conversationID string, queueControlsInstalled, authWaitsInstalled bool) (bool, error) {
	runningActiveClause := `t.status='running'
		AND EXISTS (SELECT 1 FROM workspace_agent_turn_jobs j WHERE j.turn_id=t.id AND j.state='leased' AND j.lease_until > clock_timestamp())
		AND NOT EXISTS (SELECT 1 FROM workspace_agent_action_proposals p WHERE p.conversation_id=t.conversation_id AND p.turn_id=t.id AND p.status='pending')
		AND NOT EXISTS (SELECT 1 FROM workspace_agent_events e WHERE e.turn_id=t.id AND e.type='question.requested')`
	if authWaitsInstalled {
		runningActiveClause += ` AND NOT EXISTS (SELECT 1 FROM chat_authorization_waits w WHERE w.conversation_id=t.conversation_id AND w.turn_id=t.id AND w.state='pending')`
	}
	queuedActiveClause := `t.status='queued'`
	if queueControlsInstalled {
		queuedActiveClause = `t.status='queued' AND NOT EXISTS (SELECT 1 FROM workspace_chat_queue_controls qc WHERE qc.conversation_id=t.conversation_id AND qc.paused)`
	}
	var active bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM workspace_agent_turns t WHERE t.conversation_id=$1 AND ((`+runningActiveClause+`) OR (`+queuedActiveClause+`))
		UNION ALL SELECT 1 FROM workspace_agent_repository_clone_jobs WHERE conversation_id=$1 AND state IN ('queued','running')
	)`, conversationID).Scan(&active)
	return active, err
}

func cancelPendingConversationWorkTx(ctx context.Context, tx pgx.Tx, conversationID string, now time.Time, authWaitsInstalled bool) error {
	if _, err := tx.Exec(ctx, `UPDATE workspace_agent_turns SET status='canceled',updated_at=$2,completed_at=COALESCE(completed_at,$2) WHERE conversation_id=$1 AND status IN ('queued','running')`, conversationID, now); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE workspace_agent_turn_jobs SET state='canceled',lease_owner=NULL,lease_token=NULL,lease_until=NULL,updated_at=$2,completed_at=COALESCE(completed_at,$2) WHERE turn_id IN (SELECT id FROM workspace_agent_turns WHERE conversation_id=$1) AND state IN ('queued','leased')`, conversationID, now); err != nil {
		return err
	}
	if !authWaitsInstalled {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE chat_authorization_waits SET state='cancelled',updated_at=$2 WHERE conversation_id=$1 AND state='pending'`, conversationID, now)
	return err
}

func checkActiveRoleAgentSessionsTx(ctx context.Context, tx pgx.Tx, conversationID string) error {
	installed, err := pgTableInstalled(ctx, tx, "role_agent_sessions")
	if err != nil || !installed {
		return err
	}
	var active bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM role_agent_sessions WHERE conversation_id=$1 AND status='working')`, conversationID).Scan(&active); err != nil {
		return err
	}
	if active {
		return ErrTurnActive
	}
	return nil
}
