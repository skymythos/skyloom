package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"sort"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func dispatchScopeKey(o ProjectThreadDispatchOperation) string {
	return dispatchHash([]string{o.OrganizationID, o.UserID, o.WorkspaceID, o.ProjectID, o.ParentConversationID})
}

// validateDispatchDependencies 在作用域串行锁内检查当前图。读取旧文档时空依赖自然兼容。
func validateDispatchDependencies(next ProjectThreadDispatchOperation, current map[string]dispatchRecord) error {
	for _, dependency := range next.Dependencies {
		upstream, ok := current[dependency.WorkItemID]
		if !ok {
			return ErrForbidden
		}
		if upstream.Operation.OperationRevision != dependency.OperationRevision {
			return ErrConflict
		}
	}
	graph := make(map[string][]api.WorkItemDependency, len(current)+1)
	for work, record := range current {
		graph[work] = record.Operation.Dependencies
	}
	graph[next.WorkItemID] = next.Dependencies
	if dispatchDependencyCycle(graph, next.WorkItemID) {
		return ErrConflict
	}
	return nil
}

func dispatchDependencyCycle(graph map[string][]api.WorkItemDependency, next string) bool {
	visiting, visited := map[string]bool{}, map[string]bool{}
	var walk func(string) bool
	walk = func(work string) bool {
		if visiting[work] {
			return true
		}
		if visited[work] {
			return false
		}
		visiting[work] = true
		for _, dependency := range graph[work] {
			if walk(dependency.WorkItemID) {
				return true
			}
		}
		visiting[work] = false
		visited[work] = true
		return false
	}
	return walk(next)
}

func currentDispatches(records []dispatchRecord) map[string]dispatchRecord {
	current := make(map[string]dispatchRecord, len(records))
	for _, record := range records {
		work := record.Operation.WorkItemID
		if old, ok := current[work]; !ok || old.Operation.OperationRevision < record.Operation.OperationRevision {
			current[work] = record
		}
	}
	return current
}

// ListProjectWorkItems 仅输出当前工作版本；依赖状态由当前 Runner 证据计算。
func (a *Application) ListProjectWorkItems(ctx context.Context, p iam.Principal, workspace, project, parent string) ([]api.ProjectWorkItem, error) {
	if a == nil {
		return nil, ErrCapabilityUnavailable
	}
	raw, err := a.ProjectOperation(ctx, p, api.Request{Operation: "project.thread.snapshot", WorkspaceID: workspace, ProjectID: project, ConversationID: parent})
	if err != nil {
		return nil, err
	}
	var snapshot api.ProjectThreadSnapshot
	if json.Unmarshal(raw, &snapshot) != nil {
		return nil, ErrAgentServerUnavailable
	}
	return a.ListProjectWorkItemsFromSnapshot(ctx, p, workspace, project, parent, snapshot)
}

// ListProjectWorkItemsFromSnapshot 使用同一 Runner 事务快照投影工作项，不再读取更新后的 Thread。
func (a *Application) ListProjectWorkItemsFromSnapshot(ctx context.Context, p iam.Principal, workspace, project, parent string, snapshot api.ProjectThreadSnapshot) ([]api.ProjectWorkItem, error) {
	if a == nil || a.dispatches == nil {
		return nil, ErrCapabilityUnavailable
	}
	if !canReadDispatchScope(p, workspace) || !validDispatchIDs(ProjectThreadDispatchRequest{WorkspaceID: workspace, ProjectID: project, ParentConversationID: parent, WorkItemID: "scope"}) {
		return nil, ErrForbidden
	}
	if snapshot.WorkspaceID != workspace || snapshot.ProjectID != project || snapshot.ParentConversationID != parent {
		return nil, ErrForbidden
	}
	authority, routeErr := a.RunnerDispatchAuthority(ctx, p, workspace, project, parent)
	if routeErr != nil {
		return nil, routeErr
	}
	if authority != nil {
		if snapshot.DispatchAuthority == nil || *snapshot.DispatchAuthority != *authority {
			return nil, ErrAgentServerUnavailable
		}
		return append([]api.ProjectWorkItem{}, snapshot.WorkItems...), nil
	}
	records, err := a.dispatchRecordsForScope(ctx, p, workspace, project, parent)
	if err != nil {
		return nil, err
	}
	current := currentDispatches(dispatchRecordsForOrganization(records, dispatchOrganization(p, workspace)))
	threads, err := snapshotDispatchThreads(snapshot.Threads, workspace, project, parent)
	if err != nil {
		return nil, err
	}
	return snapshotDispatchItems(current, threads), nil
}

func dispatchRecordsForOrganization(records []dispatchRecord, organization string) []dispatchRecord {
	filtered := records[:0]
	for _, record := range records {
		if record.Operation.OrganizationID == organization {
			filtered = append(filtered, record)
		}
	}
	return filtered
}

func snapshotDispatchThreads(values []api.Thread, workspace, project, parent string) (map[string]api.Thread, error) {
	threads := make(map[string]api.Thread, len(values))
	for _, thread := range values {
		if thread.WorkspaceID != workspace || thread.ProjectID != project || thread.ParentConversationID != parent {
			return nil, ErrForbidden
		}
		threads[thread.ID] = thread
	}
	return threads, nil
}

func snapshotDispatchItems(current map[string]dispatchRecord, threads map[string]api.Thread) []api.ProjectWorkItem {
	items := make([]api.ProjectWorkItem, 0, len(current))
	for work, record := range current {
		o := record.Operation
		item := api.ProjectWorkItem{ID: work, OperationID: o.ID, OperationRevision: o.OperationRevision, ThreadID: o.ThreadID, TurnID: o.TurnID, Title: o.Title, Phase: o.Phase, Priority: o.Priority, FailureCode: o.FailureCode, FailureMessage: o.FailureMessage, Dependencies: []api.WorkItemDependencyState{}, CreatedAt: o.CreatedAt, UpdatedAt: o.UpdatedAt}
		for _, dep := range o.Dependencies {
			item.Dependencies = append(item.Dependencies, projectWorkDependencyFromSnapshot(o, dep, current, threads))
		}
		if thread, ok := threads[o.ThreadID]; ok && thread.WorkItemID == o.WorkItemID && thread.OperationRevision == o.OperationRevision {
			item.RequirementsRevision = thread.RequirementsRevision
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items
}

func projectWorkDependencyFromSnapshot(downstream ProjectThreadDispatchOperation, dep api.WorkItemDependency, current map[string]dispatchRecord, threads map[string]api.Thread) api.WorkItemDependencyState {
	state, o, ok := dependencyUpstream(downstream, dep, current)
	if !ok {
		return state
	}
	thread, found := threads[o.ThreadID]
	if !found || o.TurnID == "" {
		state.Reason = "上游执行尚未出现在快照中"
		return state
	}
	if !checkThreadDependencyBinding(&state, thread) {
		return state
	}
	if dep.Condition == "execution_succeeded" {
		return snapshotExecutionDependency(state, thread)
	}
	return acceptedDeliveryDependency(state, thread)
}

func snapshotExecutionDependency(state api.WorkItemDependencyState, thread api.Thread) api.WorkItemDependencyState {
	if thread.Overview != nil && thread.Overview.ExecutionState == "succeeded" && thread.Overview.ExecutionGeneration == thread.ExecutionGeneration {
		state.State = "satisfied"
	} else {
		state.Reason = "等待上游执行成功"
	}
	return state
}

func dependencyUpstream(downstream ProjectThreadDispatchOperation, dep api.WorkItemDependency, current map[string]dispatchRecord) (api.WorkItemDependencyState, ProjectThreadDispatchOperation, bool) {
	state := api.WorkItemDependencyState{WorkItemDependency: dep, DownstreamWorkItemID: downstream.WorkItemID, State: "waiting"}
	upstream, ok := current[dep.WorkItemID]
	if !ok || upstream.Operation.OrganizationID != downstream.OrganizationID || upstream.Operation.UserID != downstream.UserID {
		state.State, state.Reason = "stale", "上游工作项不存在或无权访问"
		return state, ProjectThreadDispatchOperation{}, false
	}
	o := upstream.Operation
	if o.OperationRevision != dep.OperationRevision {
		state.State, state.Reason = "stale", "上游工作项版本已变化"
		return state, o, false
	}
	state.ThreadID, state.TurnID = o.ThreadID, o.TurnID
	return state, o, true
}

func checkThreadDependencyBinding(state *api.WorkItemDependencyState, thread api.Thread) bool {
	dep := state.WorkItemDependency
	if thread.OperationRevision < dep.OperationRevision || thread.RequirementsRevision == 0 {
		state.Reason = "上游执行版本尚未绑定"
		return false
	}
	if thread.WorkItemID != dep.WorkItemID || thread.OperationRevision != dep.OperationRevision || thread.RequirementsRevision != dep.RequirementsRevision {
		state.State, state.Reason = "stale", "上游要求版本已变化"
		return false
	}
	return true
}

func (a *Application) dispatchThread(ctx context.Context, p iam.Principal, o ProjectThreadDispatchOperation) (api.Thread, error) {
	raw, err := a.ProjectOperation(ctx, p, api.Request{Operation: "project.thread.get", WorkspaceID: o.WorkspaceID, ProjectID: o.ProjectID, ConversationID: o.ThreadID})
	if err != nil {
		return api.Thread{}, err
	}
	var thread api.Thread
	if json.Unmarshal(raw, &thread) != nil || thread.ID != o.ThreadID || thread.WorkspaceID != o.WorkspaceID || thread.ProjectID != o.ProjectID || thread.ParentConversationID != o.ParentConversationID {
		return api.Thread{}, ErrForbidden
	}
	return thread, nil
}

func (a *Application) projectWorkDependency(ctx context.Context, p iam.Principal, downstream ProjectThreadDispatchOperation, dep api.WorkItemDependency, current map[string]dispatchRecord) (api.WorkItemDependencyState, error) {
	state, o, ok := dependencyUpstream(downstream, dep, current)
	if !ok {
		return state, nil
	}
	if o.ThreadID == "" || o.TurnID == "" {
		state.Reason = "上游尚未受理执行"
		return state, nil
	}
	thread, err := a.dispatchThread(ctx, p, o)
	if err != nil {
		return state, err
	}
	if !checkThreadDependencyBinding(&state, thread) {
		return state, nil
	}
	if dep.Condition == "delivery_accepted" {
		return acceptedDeliveryDependency(state, thread), nil
	}
	return a.executionDependency(ctx, p, o, thread, state)
}

func acceptedDeliveryDependency(state api.WorkItemDependencyState, thread api.Thread) api.WorkItemDependencyState {
	dep := state.WorkItemDependency
	if thread.ReviewStatus == api.ThreadReviewAccepted && thread.Overview != nil && thread.Overview.ReviewState == "accepted" && thread.Overview.LatestDelivery != nil && thread.Overview.LatestDelivery.WorkItemID == dep.WorkItemID && thread.Overview.LatestDelivery.RequirementsRevision == dep.RequirementsRevision && thread.Overview.LatestDelivery.ExecutionGeneration == thread.ExecutionGeneration {
		state.State, state.DeliveryID = "satisfied", thread.Overview.LatestDelivery.ID
		return state
	}
	state.Reason = "等待上游交付验收"
	return state
}

func (a *Application) executionDependency(ctx context.Context, p iam.Principal, o ProjectThreadDispatchOperation, thread api.Thread, state api.WorkItemDependencyState) (api.WorkItemDependencyState, error) {
	dep := state.WorkItemDependency
	inspector, ok := a.turns.repository.(interface {
		GetThreadTurnExecution(context.Context, string, string, string, string) (api.TurnExecution, error)
	})
	if !ok {
		return state, ErrCapabilityUnavailable
	}
	execution, err := inspector.GetThreadTurnExecution(ctx, p.SubjectID, o.WorkspaceID, o.ThreadID, o.TurnID)
	if err != nil {
		return state, err
	}
	if execution.WorkItemID != dep.WorkItemID || execution.RequirementsRevision != dep.RequirementsRevision || execution.ExecutionGeneration != thread.ExecutionGeneration || execution.TurnID != o.TurnID {
		state.State, state.Reason = "stale", "上游执行版本已变化"
		return state, nil
	}
	if execution.Status == string(TurnSucceeded) {
		state.State = "satisfied"
	} else if execution.Status == string(TurnFailed) || execution.Status == string(TurnCanceled) {
		state.State, state.Reason = "blocked", "上游执行未成功"
	} else {
		state.Reason = "等待上游执行成功"
	}
	return state, nil
}

func (r *LocalConversationRepository) GetThreadTurnExecution(ctx context.Context, user, workspace, conversation, turn string) (api.TurnExecution, error) {
	var execution api.TurnExecution
	err := r.call(ctx, user, api.Request{Operation: api.OperationTurnExecutionGet, WorkspaceID: workspace, ConversationID: conversation, TurnID: turn}, &execution)
	return execution, err
}

func (r *LocalConversationRepository) FindThreadTurnExecutionAcceptance(ctx context.Context, user, workspace, key string) (api.Acceptance, error) {
	var acceptance api.Acceptance
	err := r.call(ctx, user, api.Request{Operation: "find", WorkspaceID: workspace, IdempotencyKey: key}, &acceptance)
	return acceptance, err
}

// dispatchDependenciesReady 只在提交副作用前核验当前上游；已受理的下游由原幂等键对账，不自动重放。
func (a *Application) dispatchDependenciesReady(ctx context.Context, p iam.Principal, record *dispatchRecord) (bool, error) {
	o := &record.Operation
	if len(o.Dependencies) == 0 {
		return true, nil
	}
	records, err := a.dispatchRecordsForScope(ctx, p, o.WorkspaceID, o.ProjectID, o.ParentConversationID)
	if err != nil {
		return false, err
	}
	current := currentDispatches(records)
	for _, dependency := range o.Dependencies {
		state, stateErr := a.projectWorkDependency(ctx, p, *o, dependency, current)
		if stateErr != nil {
			return false, stateErr
		}
		if state.State == "satisfied" {
			continue
		}
		blockDispatchOnDependency(record, state)
		return false, nil
	}
	if o.FailureCode == "dependency_waiting" || o.FailureCode == "dependency_stale" {
		o.FailureCode, o.FailureMessage = "", ""
	}
	return true, nil
}

func blockDispatchOnDependency(record *dispatchRecord, state api.WorkItemDependencyState) {
	o := &record.Operation
	if o.Phase != "blocked" && o.Phase != "pending_capacity" {
		record.ResumePhase = o.Phase
	}
	o.Phase = "blocked"
	o.FailureCode = "dependency_waiting"
	if state.State == "stale" {
		o.FailureCode = "dependency_stale"
	}
	o.FailureMessage = state.Reason
}

func (a *Application) dispatchCapacityAvailable(ctx context.Context, p iam.Principal, o ProjectThreadDispatchOperation) (bool, error) {
	raw, err := a.ProjectOperation(ctx, p, api.Request{Operation: "project.thread.snapshot", WorkspaceID: o.WorkspaceID, ProjectID: o.ProjectID, ConversationID: o.ParentConversationID})
	if errors.Is(err, ErrInvalid) || errors.Is(err, ErrCapabilityUnavailable) {
		// 旧 Runner 或测试仓储不能给出容量事实；实际硬上限仍由 Runner 准入。
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if len(raw) == 0 {
		return true, nil
	}
	var snapshot api.ProjectThreadSnapshot
	if json.Unmarshal(raw, &snapshot) != nil || snapshot.WorkspaceID != o.WorkspaceID || snapshot.ProjectID != o.ProjectID || snapshot.ParentConversationID != o.ParentConversationID {
		return false, ErrAgentServerUnavailable
	}
	return !snapshot.Capacity.Known || snapshot.Capacity.Available > 0, nil
}
