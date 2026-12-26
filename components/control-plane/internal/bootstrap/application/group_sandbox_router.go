package application

import (
	"context"
	"errors"
	"sync"
	"time"

	workspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runtime "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/group"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type groupSandboxRouteKey struct{}

type groupSandboxRouter struct {
	pool    *pgxpool.Pool
	runtime *runtime.Service
}

func (r groupSandboxRouter) resolve(ctx context.Context, p iam.Principal, q api.Request) (workspace.RuntimeAccess, bool, error) {
	groupID, err := r.groupID(ctx, p, q)
	if err != nil || groupID == "" {
		return workspace.RuntimeAccess{}, groupID != "", err
	}
	if q.WorkspaceID != "" && !p.CanAccessWorkspace(q.WorkspaceID) {
		return workspace.RuntimeAccess{}, true, groups.ErrForbidden
	}
	access, err := r.runtime.Acquire(ctx, groupID, p.SubjectID)
	if err != nil {
		return workspace.RuntimeAccess{}, true, err
	}
	if !groupRuntimeMatchesConstraint(ctx, p.SubjectID, access) {
		_ = r.runtime.Release(ctx, groupID, access.LeaseID)
		return workspace.RuntimeAccess{}, true, workspace.ErrUnavailable
	}
	return workspace.RuntimeAccess{RuntimeEndpoint: workspace.RuntimeEndpoint{
		BaseURL: access.RuntimeEndpoint, Generation: access.Generation, GroupID: groupID, BearerToken: access.BearerToken,
	}, Close: r.keepLease(ctx, access, p.SubjectID)}, true, nil
}

func groupRuntimeMatchesConstraint(ctx context.Context, user string, access runtime.Access) bool {
	pinned, ok := environment.RuntimeConstraintFromContext(ctx)
	if !ok {
		return true
	}
	return pinned.OwnerID == user && pinned.EnvironmentID == access.EnvironmentID && pinned.Generation == access.Generation && pinned.MachineID == ""
}

func (r groupSandboxRouter) groupID(ctx context.Context, p iam.Principal, q api.Request) (string, error) {
	hint, _ := ctx.Value(groupSandboxRouteKey{}).(string)
	var id string
	var err error
	switch {
	case q.ConversationID != "":
		id, err = r.conversationGroup(ctx, p, q.WorkspaceID, q.ConversationID)
	case q.IdempotencyKey != "":
		err = r.pool.QueryRow(ctx, `SELECT group_id FROM fusion_group_executions WHERE owner_id=$1 AND workspace_id=$2 AND native_key=$3`, p.SubjectID, q.WorkspaceID, q.IdempotencyKey).Scan(&id)
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		if hint != "" {
			return hint, err
		}
		return id, err
	}
	if hint != "" && id != "" && hint != id {
		return hint, groups.ErrForbidden
	}
	if id != "" {
		return id, nil
	}
	return hint, nil
}

func (r groupSandboxRouter) conversationGroup(ctx context.Context, p iam.Principal, workspaceID, conversationID string) (string, error) {
	rows, err := r.pool.Query(ctx, `SELECT group_id,workspace_id FROM fusion_group_execution_conversations WHERE owner_id=$1 AND ($2='' OR workspace_id=$2) AND conversation_id=$3`, p.SubjectID, workspaceID, conversationID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var groupID string
	for rows.Next() {
		var id, workspace string
		if err = rows.Scan(&id, &workspace); err != nil {
			return "", err
		}
		if !p.CanAccessWorkspace(workspace) || (groupID != "" && groupID != id) {
			return id, groups.ErrForbidden
		}
		groupID = id
	}
	return groupID, rows.Err()
}

// A turn monitor can outlive its acceptance RPC; only its explicit Close releases
// the lease. Failed renewals stop extending it and cannot resurrect a dissolved group.
func (r groupSandboxRouter) keepLease(ctx context.Context, access runtime.Access, user string) func() {
	leaseCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan struct{})
	go safego.Run("application.group_sandbox_keep_lease", func() {
		defer close(done)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-leaseCtx.Done():
				return
			case <-ticker.C:
				callCtx, stop := context.WithTimeout(leaseCtx, 10*time.Second)
				_, err := r.runtime.Renew(callCtx, access.GroupChatID, user, access.LeaseID)
				stop()
				if err != nil {
					return
				}
			}
		}
	})
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			<-done
			callCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer stop()
			_ = r.runtime.Release(callCtx, access.GroupChatID, access.LeaseID)
		})
	}
}
