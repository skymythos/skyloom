package application

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupmaterials"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	runtime "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/group"
	"github.com/jackc/pgx/v5/pgxpool"
)

type groupExecutionContentDeleter interface {
	DeleteGroupExecutionContent(context.Context, string) error
	DeleteGroupWorkContent(context.Context, string) error
}

type groupSandboxCleaner struct {
	pool      *pgxpool.Pool
	groups    *groups.Service
	materials *groupmaterials.Service
	works     *collaborationrun.PostgresRepository
	reports   nativereport.Postgres
	bodies    groupExecutionContentDeleter
}

type groupDeletionScope struct {
	groups, executions, snapshots []string
}

func (c groupSandboxCleaner) scope(ctx context.Context, id string) (groupDeletionScope, error) {
	var scope groupDeletionScope
	queries := []struct {
		sql    string
		result *[]string
	}{
		{`SELECT ARRAY(SELECT $1 UNION SELECT alias_group_id FROM fusion_group_aliases WHERE group_id=$1)`, &scope.groups},
		{`SELECT ARRAY(SELECT id FROM fusion_group_executions WHERE group_id=$1 OR group_id IN (SELECT alias_group_id FROM fusion_group_aliases WHERE group_id=$1) UNION SELECT execution_id FROM fusion_work_intakes WHERE scope->>'GroupID'=$1 OR scope->>'GroupID' IN (SELECT alias_group_id FROM fusion_group_aliases WHERE group_id=$1))`, &scope.executions},
		{`SELECT ARRAY(SELECT id FROM fusion_group_snapshots WHERE group_id=$1 OR group_id IN (SELECT alias_group_id FROM fusion_group_aliases WHERE group_id=$1))`, &scope.snapshots},
	}
	for _, query := range queries {
		if err := c.pool.QueryRow(ctx, query.sql, id).Scan(query.result); err != nil {
			return scope, err
		}
	}
	return scope, nil
}

// DeleteGroupData is retried after the runtime and volume are confirmed absent.
// Object prefixes are erased before receipt rows, keeping their scope recoverable.
func (c groupSandboxCleaner) DeleteGroupData(ctx context.Context, id string) error {
	if err := c.groups.RequireDissolved(ctx, id); err != nil {
		return err
	}
	scope, err := c.scope(ctx, id)
	if err != nil {
		return err
	}
	if err = c.materials.DeleteGroupData(ctx, id, scope.executions, scope.snapshots); err != nil {
		return err
	}
	for _, execution := range scope.executions {
		if err = c.bodies.DeleteGroupExecutionContent(ctx, execution); err != nil {
			return err
		}
	}
	if err = c.deleteGroupWorks(ctx, id); err != nil {
		return err
	}
	if err = c.deleteExecutionRows(ctx, scope.groups); err != nil {
		return err
	}
	return c.groups.DeleteGroupData(ctx, id)
}

func (c groupSandboxCleaner) deleteGroupWorks(ctx context.Context, id string) error {
	scope, err := c.works.CollectGroupScope(ctx, id)
	if err != nil {
		return err
	}
	for _, rootID := range scope.RootIDs {
		if err = c.bodies.DeleteGroupWorkContent(ctx, rootID); err != nil {
			return err
		}
	}
	if err = c.reports.DeleteGroupData(ctx, id, c.bodies); err != nil {
		return err
	}
	return c.works.DeleteGroupData(ctx, id)
}

func (c groupSandboxCleaner) deleteExecutionRows(ctx context.Context, ids []string) error {
	return groups.DeleteGroupExecutionAndOptionalRows(ctx, c.pool, ids)
}

func runGroupSandboxLifecycle(ctx context.Context, sandboxes *runtime.Service, groups *groups.Service, channels groupChannelPurgeStore) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		channelErr := reconcileGroupChannelPurges(ctx, sandboxes, groups, channels)
		if err := errors.Join(channelErr, reconcileGroupSandboxes(ctx, sandboxes, groups)); err != nil && ctx.Err() == nil {
			slog.Warn("group sandbox reconciliation incomplete", "reason", "retry_pending")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func reconcileGroupChannelPurges(ctx context.Context, sandboxes *runtime.Service, service *groups.Service, channels groupChannelPurgeStore) error {
	if channels == nil {
		return nil
	}
	pending, err := channels.PendingGroupPurges(ctx, 100)
	if err != nil {
		return err
	}
	var failures []error
	for _, request := range pending {
		callCtx, cancel := context.WithTimeout(ctx, time.Minute)
		channel := groups.Channel{NamespaceID: request.NamespaceID, Provider: request.Provider, InstallationID: request.InstallationID, ExternalGroupID: request.ChatID}
		id, callErr := service.ConfirmChannelDissolved(callCtx, channel)
		if callErr == nil {
			callErr = sandboxes.DestroyDissolved(callCtx, id)
		}
		if callErr == nil {
			callErr = channels.DeleteGroupChat(callCtx, request.Provider, request.TenantID, request.ChatID)
		}
		if callErr == nil {
			callErr = service.MarkDissolutionPurged(callCtx, id)
		}
		if callErr == nil {
			request.GroupChatID = id
			callErr = channels.CompleteGroupPurge(callCtx, request)
		}
		cancel()
		if callErr != nil {
			failures = append(failures, callErr)
		}
	}
	return errors.Join(failures...)
}

func reconcileGroupSandboxes(ctx context.Context, sandboxes *runtime.Service, groups *groups.Service) error {
	ids, err := groups.PendingDissolutions(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, id := range ids {
		callCtx, cancel := context.WithTimeout(ctx, time.Minute)
		err = sandboxes.DestroyDissolved(callCtx, id)
		if err == nil {
			err = groups.MarkDissolutionPurged(callCtx, id)
		}
		cancel()
		if err != nil {
			failures = append(failures, err)
		}
	}
	callCtx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	return errors.Join(append(failures, sandboxes.Reconcile(callCtx))...)
}
