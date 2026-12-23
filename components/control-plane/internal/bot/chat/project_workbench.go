package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workbench"
	environment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type ProjectWorkbenchRequest struct {
	WorkspaceID, ProjectID, ParentConversationID string
	AfterCursor                                  uint64
	Limit                                        int
	ProjectionOnly                               bool
	From, To                                     *time.Time
}

type workbenchTarget struct {
	ID, UserID, OrganizationID string
	Scope                      api.ProjectWorkbenchScope
	Constraint                 environment.RuntimeConstraint
}

type workbenchRecord struct {
	Target         workbenchTarget
	Version        uint64
	Signature      string
	DispatchCursor uint64
	RetainedAfter  uint64
	Snapshot       api.ProjectWorkbenchSnapshot
	refreshedAt    time.Time
	claimed        bool
}

func (r workbenchRecord) claimExpiry() *time.Time {
	if !r.claimed {
		return nil
	}
	return &r.refreshedAt
}

type projectWorkbenchRepository interface {
	RegisterWorkbench(context.Context, workbenchTarget) error
	NextWorkbench(context.Context) (workbenchTarget, error)
	ReadWorkbench(context.Context, workbenchTarget, uint64, int) (workbenchRecord, api.ProjectWorkbenchEvents, error)
	CommitWorkbench(context.Context, workbenchRecord, api.ProjectWorkbenchSnapshot, []api.ProjectSourceEvent, uint64) (api.ProjectWorkbenchSnapshot, error)
	WorkbenchDispatchEvents(context.Context, workbenchTarget, uint64) ([]api.ProjectSourceEvent, uint64, error)
	WorkbenchCycleEvents(context.Context, workbenchTarget) ([]workbenchCycleEvent, error)
	MarkWorkbenchStale(context.Context, workbenchRecord, string) error
}

type projectWorkbenchClaimer interface {
	ClaimWorkbench(context.Context) (workbenchRecord, error)
	ReleaseWorkbench(context.Context, string, time.Time) error
}

// registerProjectWorkbenchMutation 在主会话绑定或人工创建线程后登记后台观察目标。
// 以 Runner 返回的权威父会话为准，重试同一命令时可重新登记。
func (a *Application) registerProjectWorkbenchMutation(ctx context.Context, p iam.Principal, request api.Request, result json.RawMessage) error {
	repo, ok := a.dispatches.(projectWorkbenchRepository)
	if !ok {
		return nil
	}
	var parent string
	switch request.Operation {
	case "project.main.bind":
		var project api.Project
		if err := json.Unmarshal(result, &project); err != nil {
			return ErrAgentServerUnavailable
		}
		parent = project.MainConversationID
	case "project.thread.create":
		var thread api.Thread
		if err := json.Unmarshal(result, &thread); err != nil {
			return ErrAgentServerUnavailable
		}
		parent = thread.ParentConversationID
	default:
		return nil
	}
	if parent == "" {
		return ErrAgentServerUnavailable
	}
	ctx, _, target, err := a.workbenchAccess(ctx, p, ProjectWorkbenchRequest{WorkspaceID: request.WorkspaceID, ProjectID: request.ProjectID, ParentConversationID: parent})
	if err != nil {
		return err
	}
	return repo.RegisterWorkbench(ctx, target)
}

// GetProjectWorkbench 初次或恢复时摄入持久源事实，返回同一投影事务的快照与水位。
func (a *Application) GetProjectWorkbench(ctx context.Context, p iam.Principal, q ProjectWorkbenchRequest) (api.ProjectWorkbenchSnapshot, error) {
	ctx, p, target, err := a.workbenchAccess(ctx, p, q)
	if err != nil {
		return api.ProjectWorkbenchSnapshot{}, err
	}
	repo, ok := a.dispatches.(projectWorkbenchRepository)
	if !ok {
		return api.ProjectWorkbenchSnapshot{}, ErrCapabilityUnavailable
	}
	if err = repo.RegisterWorkbench(ctx, target); err != nil {
		return api.ProjectWorkbenchSnapshot{}, err
	}
	value, err := a.refreshWorkbench(ctx, p, target, repo)
	if err == nil {
		return value, nil
	}
	return workbenchFallback(ctx, repo, target, value, err)
}

func (a *Application) GetProjectWorkbenchEvents(ctx context.Context, p iam.Principal, q ProjectWorkbenchRequest) (api.ProjectWorkbenchEvents, error) {
	var stale bool
	if !q.ProjectionOnly {
		value, err := a.GetProjectWorkbench(ctx, p, q)
		if err != nil {
			return api.ProjectWorkbenchEvents{}, err
		}
		stale = value.Stale
	}
	ctx, _, target, err := a.workbenchAccess(ctx, p, q)
	if err != nil {
		return api.ProjectWorkbenchEvents{}, err
	}
	repo, ok := a.dispatches.(projectWorkbenchRepository)
	if !ok {
		return api.ProjectWorkbenchEvents{}, ErrCapabilityUnavailable
	}
	record, events, err := repo.ReadWorkbench(ctx, target, q.AfterCursor, q.Limit)
	if errors.Is(err, ErrNotFound) {
		return workbench.Reset(target.Scope), nil
	}
	if err != nil {
		return api.ProjectWorkbenchEvents{}, err
	}
	if stale || !record.matches(target) {
		return workbench.Reset(target.Scope), nil
	}
	if q.ProjectionOnly {
		record.Snapshot = workbench.ObservedSnapshot(record.Snapshot, time.Now())
	}
	return workbench.EventPage(record.Snapshot, q.AfterCursor, events), nil
}

// GetProjectWorkbenchAnalytics 时间窗口仅影响统计，不改变工作台事件身份或执行状态。
func (a *Application) GetProjectWorkbenchAnalytics(ctx context.Context, p iam.Principal, q ProjectWorkbenchRequest) (api.ProjectAnalytics, error) {
	ctx, p, target, err := a.workbenchAccess(ctx, p, q)
	if err != nil {
		return api.ProjectAnalytics{}, err
	}
	if q.From != nil && q.To != nil && !q.From.Before(*q.To) {
		return api.ProjectAnalytics{}, ErrInvalid
	}
	value, _ := json.Marshal(struct {
		From *time.Time `json:"from,omitempty"`
		To   *time.Time `json:"to,omitempty"`
	}{q.From, q.To})
	raw, err := a.ProjectOperation(ctx, p, api.Request{Operation: "project.thread.analytics", WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ConversationID: q.ParentConversationID, Value: value})
	var result api.ProjectAnalytics
	if err == nil && json.Unmarshal(raw, &result) != nil {
		err = ErrAgentServerUnavailable
	}
	if err == nil {
		err = a.mergeWorkbenchDispatchCycles(ctx, target, &result)
	}
	return result, err
}

func (a *Application) workbenchAccess(ctx context.Context, p iam.Principal, q ProjectWorkbenchRequest) (context.Context, iam.Principal, workbenchTarget, error) {
	var target workbenchTarget
	if !a.validWorkbenchPrincipal(p, q) {
		return ctx, p, target, ErrForbidden
	}
	current, err := a.activeWorkbenchPrincipal(ctx, p, q)
	if err != nil {
		return ctx, p, target, err
	}
	if a.ResolveProjectDispatchMachine != nil {
		machine, e := a.ResolveProjectDispatchMachine(ctx, current.SubjectID, q.WorkspaceID, q.ProjectID, q.ParentConversationID)
		if e != nil {
			return ctx, p, target, e
		}
		ctx = environment.WithMachine(ctx, machine)
	}
	binding, err := a.turns.GetConversationBinding(ctx, current.SubjectID, q.ParentConversationID)
	if err != nil {
		return ctx, p, target, err
	}
	if !q.matchesParent(binding, current.SubjectID) {
		return ctx, p, target, ErrForbidden
	}
	if err = a.validateWorkbenchMain(ctx, current, q); err != nil {
		return ctx, p, target, err
	}
	machine, _ := environment.Selected(ctx)
	constraint, _ := environment.RuntimeConstraintFromContext(ctx)
	target = makeWorkbenchTarget(current.SubjectID, dispatchOrganization(current, q.WorkspaceID), q, machine, binding.EnvironmentGeneration, constraint)
	return ctx, current, target, nil
}

func makeWorkbenchTarget(user, org string, q ProjectWorkbenchRequest, machine string, generation uint64, constraint environment.RuntimeConstraint) workbenchTarget {
	id := dispatchHash([]string{org, user, q.WorkspaceID, q.ProjectID, q.ParentConversationID, machine})
	scope := api.ProjectWorkbenchScope{WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID, ParentConversationID: q.ParentConversationID, MachineID: machine, RuntimeGeneration: generation}
	scope.Key = dispatchHash([]any{id, generation})
	return workbenchTarget{ID: id, UserID: user, OrganizationID: org, Scope: scope, Constraint: constraint}
}
