package workspaceagent

import (
	"context"
	"errors"
	"time"

	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

var errWorkbenchSourceRegression = errors.New("workbench source cursor regressed")

func (a *Application) refreshWorkbench(ctx context.Context, p iam.Principal, t workbenchTarget, repo projectWorkbenchRepository) (api.ProjectWorkbenchSnapshot, error) {
	old, _, err := repo.ReadWorkbench(ctx, t, 0, 1)
	if err != nil {
		return api.ProjectWorkbenchSnapshot{}, err
	}
	return a.refreshWorkbenchFromRecord(ctx, p, t, repo, old)
}

func (a *Application) refreshWorkbenchFromRecord(ctx context.Context, p iam.Principal, t workbenchTarget, repo projectWorkbenchRepository, old workbenchRecord) (api.ProjectWorkbenchSnapshot, error) {
	source, err := a.loadWorkbenchSource(ctx, p, t)
	if err != nil {
		return old.Snapshot, err
	}
	after, err := workbenchSourceStart(old.Snapshot, source, t)
	if err != nil {
		return old.Snapshot, err
	}
	events, err := a.workbenchRunnerEvents(ctx, p, t, after, source)
	if err != nil {
		return old.Snapshot, err
	}
	dispatchEvents, cursor, err := repo.WorkbenchDispatchEvents(ctx, t, old.DispatchCursor)
	if err != nil {
		return old.Snapshot, err
	}
	items, err := a.ListProjectWorkItemsFromSnapshot(ctx, p, t.Scope.WorkspaceID, t.Scope.ProjectID, t.Scope.ParentConversationID, source)
	if err != nil {
		return old.Snapshot, err
	}
	if err = a.mergeWorkbenchDispatchCycles(ctx, t, &source.Analytics); err != nil {
		return old.Snapshot, err
	}
	mergeWorkbenchPendingCapacity(&source.Capacity, items, source.Threads)
	snapshot := api.ProjectWorkbenchSnapshot{SchemaVersion: 1, Scope: t.Scope, SourceCursor: source.Watermark, ObservedAt: source.ObservedAt, Threads: source.Threads, WorkItems: items, Capacity: source.Capacity, Analytics: source.Analytics}
	return repo.CommitWorkbench(ctx, old, snapshot, append(events, dispatchEvents...), cursor)
}

func mergeWorkbenchPendingCapacity(capacity *api.ProjectCapacity, items []api.ProjectWorkItem, threads []api.Thread) {
	threadByID := make(map[string]api.Thread, len(threads))
	for _, thread := range threads {
		threadByID[thread.ID] = thread
	}
	for _, item := range items {
		switch item.Phase {
		case "pending_capacity", "preparing_thread", "thread_ready", "submitting", "admission_unknown":
		default:
			continue
		}
		if item.TurnID != "" {
			continue
		}
		thread, found := threadByID[item.ThreadID]
		if found && thread.WorkItemID == item.ID && thread.OperationRevision == item.OperationRevision && (thread.ActiveTurnCount > 0 || thread.LastTurnStatus == "queued") {
			continue
		}
		capacity.ProjectQueued++
	}
}

// workbenchRunnerEvents 只摄入快照水位以内的事实，后续并发事件留给下一轮。
func (a *Application) workbenchRunnerEvents(ctx context.Context, p iam.Principal, t workbenchTarget, after uint64, s api.ProjectThreadSnapshot) ([]api.ProjectSourceEvent, error) {
	events := []api.ProjectSourceEvent{}
	reset := func() []api.ProjectSourceEvent { return []api.ProjectSourceEvent{workbenchRunnerReset(t, after, s)} }
	if after < s.RetainedAfter {
		return reset(), nil
	}
	for after < s.Watermark {
		page, err := a.loadWorkbenchRunnerPage(ctx, p, t, after)
		if err != nil {
			return nil, err
		}
		if page.SchemaVersion != 1 || page.ResetRequired {
			return reset(), nil
		}
		if page.NextCursor <= after {
			return nil, errWorkbenchSourceRegression
		}
		filtered, needsReset, err := filterWorkbenchSourceEvents(page.Events, t, s.Watermark)
		if err != nil {
			return nil, err
		}
		if needsReset {
			return reset(), nil
		}
		events = append(events, filtered...)
		after = page.NextCursor
	}
	return events, nil
}

func workbenchRunnerReset(t workbenchTarget, after uint64, s api.ProjectThreadSnapshot) api.ProjectSourceEvent {
	return api.ProjectSourceEvent{SchemaVersion: 1, WorkspaceID: t.Scope.WorkspaceID, ProjectID: t.Scope.ProjectID, ParentConversationID: t.Scope.ParentConversationID, EventID: "runner-reset:" + dispatchHash([]any{t.Scope.Key, after, s.Watermark}), Type: "source.reset", OccurredAt: s.ObservedAt, CausationID: "runner-retention-or-schema"}
}

func workbenchSignature(s api.ProjectWorkbenchSnapshot) string {
	s.Watermark = 0
	s.SourceCursor = 0
	s.ObservedAt = time.Time{}
	s.Stale = false
	s.StaleReason = ""
	// 费用、token、容量及观察时间随轮询变化；它们由快照/分析查询更新，
	// 不制造业务事件。Thread/WorkItem 的业务状态仍参与缺口补偿签名。
	s.Capacity = api.ProjectCapacity{}
	s.Analytics = api.ProjectAnalytics{}
	s.Threads = append([]api.Thread(nil), s.Threads...)
	for i := range s.Threads {
		s.Threads[i].UpdatedAt = time.Time{}
	}
	s.WorkItems = append([]api.ProjectWorkItem(nil), s.WorkItems...)
	for i := range s.WorkItems {
		s.WorkItems[i].CreatedAt = time.Time{}
		s.WorkItems[i].UpdatedAt = time.Time{}
	}
	return dispatchHash(s)
}

// ReconcileProjectWorkbenches 即使面板关闭也恢复持久观察目标；每次重验主体与运行环境。
func (a *Application) ReconcileProjectWorkbenches(ctx context.Context) error {
	repo, ok := a.dispatches.(projectWorkbenchRepository)
	if !ok {
		return nil
	}
	target, err := repo.NextWorkbench(ctx)
	if err != nil {
		return err
	}
	record, _, err := repo.ReadWorkbench(ctx, target, 0, 1)
	if err != nil {
		return err
	}
	if record.Target.Scope.Key != target.Scope.Key {
		return nil // 新代次已接管观察目标，旧后台轮次不能写入过期标记。
	}
	return a.reconcileWorkbenchRecord(ctx, repo, record)
}

func (a *Application) SupportsProjectWorkbenchClaims() bool {
	_, ok := a.dispatches.(projectWorkbenchClaimer)
	return ok
}

func (a *Application) ObserveProjectWorkbench(ctx context.Context) (observed bool, resultErr error) {
	repo, ok := a.dispatches.(projectWorkbenchRepository)
	if !ok {
		return false, nil
	}
	claimer, ok := repo.(projectWorkbenchClaimer)
	if !ok {
		err := a.ReconcileProjectWorkbenches(ctx)
		if errors.Is(err, ErrNotFound) {
			return false, nil
		}
		return err == nil, err
	}
	record, err := claimer.ClaimWorkbench(ctx)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if record.claimed {
		defer func() {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer cancel()
			if releaseErr := claimer.ReleaseWorkbench(cleanup, record.Target.ID, record.refreshedAt); releaseErr != nil {
				resultErr = errors.Join(resultErr, releaseErr)
			}
		}()
	}
	if err != nil {
		return record.claimed, err
	}
	return true, a.reconcileWorkbenchRecord(ctx, repo, record)
}

func (a *Application) reconcileWorkbenchRecord(ctx context.Context, repo projectWorkbenchRepository, record workbenchRecord) error {
	target := record.Target
	if a.dispatchPrincipals == nil {
		return ErrCapabilityUnavailable
	}
	p, err := a.dispatchPrincipals.ResolveActivePrincipal(ctx, target.UserID)
	if err != nil {
		return repo.MarkWorkbenchStale(ctx, record, "access_unavailable")
	}
	if !a.canObserveWorkbenchSandbox(ctx, p, target) {
		return nil
	}
	ctx = environment.WithMachine(ctx, target.Scope.MachineID)
	if target.Constraint.OwnerID != "" {
		ctx = environment.WithRuntimeConstraint(ctx, target.Constraint)
	}
	q := ProjectWorkbenchRequest{WorkspaceID: target.Scope.WorkspaceID, ProjectID: target.Scope.ProjectID, ParentConversationID: target.Scope.ParentConversationID}
	ctx, p, current, err := a.workbenchAccess(ctx, p, q)
	if err != nil {
		return errors.Join(err, repo.MarkWorkbenchStale(ctx, record, "scope_unavailable"))
	}
	if current.Scope.Key != target.Scope.Key {
		return repo.MarkWorkbenchStale(ctx, record, "scope_changed")
	}
	return a.refreshObservedWorkbench(ctx, p, target, repo, record)
}

func (a *Application) canObserveWorkbenchSandbox(ctx context.Context, p iam.Principal, target workbenchTarget) bool {
	if target.Scope.MachineID != "" || a.sandboxCoordinator == nil {
		return true
	}
	snapshot, err := a.sandboxCoordinator.PersonalSandboxState(ctx, p)
	return err != nil || (snapshot.Exists && snapshot.Ready)
}

func (a *Application) refreshObservedWorkbench(ctx context.Context, p iam.Principal, target workbenchTarget, repo projectWorkbenchRepository, record workbenchRecord) error {
	_, err := a.refreshWorkbenchFromRecord(ctx, p, target, repo, record)
	if errors.Is(err, ErrConflict) {
		if record.claimed {
			return nil
		}
		_, valid, readErr := validWorkbenchSnapshot(ctx, repo, target)
		if readErr != nil {
			return readErr
		}
		if valid {
			return nil
		}
	}
	if err != nil {
		return errors.Join(err, repo.MarkWorkbenchStale(ctx, record, "source_unavailable"))
	}
	return err
}
