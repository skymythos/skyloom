package projectdispatch

import (
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"sort"
)

// WorkItems 投影当前工作版本；输入 Thread 必须已由调用方限制在同一作用域。
func WorkItems(records []api.ProjectDispatchRecord, threads map[string]api.Thread) []api.ProjectWorkItem {
	current := Current(records)
	items := make([]api.ProjectWorkItem, 0, len(current))
	for work, record := range current {
		o := record.Operation
		item := api.ProjectWorkItem{ID: work, OperationID: o.ID, OperationRevision: o.OperationRevision, ThreadID: o.ThreadID, TurnID: o.TurnID, Title: o.Title, Phase: o.Phase, Priority: o.Priority, FailureCode: o.FailureCode, FailureMessage: o.FailureMessage, Dependencies: []api.WorkItemDependencyState{}, CreatedAt: o.CreatedAt, UpdatedAt: o.UpdatedAt}
		for _, dep := range o.Dependencies {
			item.Dependencies = append(item.Dependencies, DependencyState(o, dep, current, threads))
		}
		if thread, ok := threads[o.ThreadID]; ok && thread.WorkItemID == o.WorkItemID && thread.OperationRevision == o.OperationRevision {
			item.RequirementsRevision = thread.RequirementsRevision
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items
}

// DependencyState 根据同一事务快照中的工作版本和 Thread 交付证据判断依赖。
func DependencyState(downstream api.ProjectDispatchOperation, dep api.WorkItemDependency, current map[string]api.ProjectDispatchRecord, threads map[string]api.Thread) api.WorkItemDependencyState {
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

func dependencyUpstream(downstream api.ProjectDispatchOperation, dep api.WorkItemDependency, current map[string]api.ProjectDispatchRecord) (api.WorkItemDependencyState, api.ProjectDispatchOperation, bool) {
	state := api.WorkItemDependencyState{WorkItemDependency: dep, DownstreamWorkItemID: downstream.WorkItemID, State: "waiting"}
	upstream, ok := current[dep.WorkItemID]
	if !ok || upstream.Operation.OrganizationID != downstream.OrganizationID || upstream.Operation.UserID != downstream.UserID {
		state.State, state.Reason = "stale", "上游工作项不存在或无权访问"
		return state, api.ProjectDispatchOperation{}, false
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

func acceptedDeliveryDependency(state api.WorkItemDependencyState, thread api.Thread) api.WorkItemDependencyState {
	dep := state.WorkItemDependency
	if thread.ReviewStatus == api.ThreadReviewAccepted && thread.Overview != nil && thread.Overview.ReviewState == "accepted" && thread.Overview.LatestDelivery != nil && thread.Overview.LatestDelivery.WorkItemID == dep.WorkItemID && thread.Overview.LatestDelivery.RequirementsRevision == dep.RequirementsRevision && thread.Overview.LatestDelivery.ExecutionGeneration == thread.ExecutionGeneration {
		state.State, state.DeliveryID = "satisfied", thread.Overview.LatestDelivery.ID
		return state
	}
	state.Reason = "等待上游交付验收"
	return state
}
