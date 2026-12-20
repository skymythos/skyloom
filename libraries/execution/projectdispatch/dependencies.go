package projectdispatch

import api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"

// ValidateDependencies 在持久化事务内拒绝旧上游版本及依赖环。
func ValidateDependencies(next api.ProjectDispatchOperation, current map[string]api.ProjectDispatchRecord) error {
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

// Current 选择每个业务工作项的最新操作版本。
func Current(records []api.ProjectDispatchRecord) map[string]api.ProjectDispatchRecord {
	current := make(map[string]api.ProjectDispatchRecord, len(records))
	for _, record := range records {
		work := record.Operation.WorkItemID
		if old, ok := current[work]; !ok || old.Operation.OperationRevision < record.Operation.OperationRevision {
			current[work] = record
		}
	}
	return current
}
