package workspaceagent

import (
	"fmt"
	"sort"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func normalizeDispatch(q ProjectThreadDispatchRequest) (ProjectThreadDispatchRequest, error) {
	q.Title = strings.TrimSpace(q.Title)
	q.Objective = strings.TrimSpace(q.Objective)
	q.Context = strings.TrimSpace(q.Context)
	q.ModelRef = normalizeDispatchModelRef(q.ModelRef)
	if err := validDispatchIdentity(q); err != nil {
		return q, err
	}
	if q.Title == "" {
		q.Title = q.Objective
		if r := []rune(q.Title); len(r) > 160 {
			q.Title = string(r[:160])
		}
	}
	if err := validDispatchContent(q); err != nil {
		return q, err
	}
	return normalizeDispatchLists(q)
}
func validDispatchIdentity(q ProjectThreadDispatchRequest) error {
	if !validDispatchIDs(q) || q.OperationRevision == 0 {
		return ErrInvalid
	}
	return nil
}
func validDispatchContent(q ProjectThreadDispatchRequest) error {
	if !validDispatchTextSize(q) || q.Priority < 0 || q.Priority > 100 || len(q.Dependencies) > 64 {
		return ErrInvalid
	}
	if q.RuntimeID != "" && !validAgentRuntime(q.RuntimeID) {
		return ErrInvalid
	}
	if q.ModelRef != nil && !validThreadModelReference(q.ModelRef) {
		return ErrInvalid
	}
	return nil
}
func validDispatchTextSize(q ProjectThreadDispatchRequest) bool {
	return q.Objective != "" && len(q.Objective) <= 32000 && len(q.Context) <= 64000 && len([]rune(q.Title)) <= 160
}
func normalizeDispatchLists(q ProjectThreadDispatchRequest) (ProjectThreadDispatchRequest, error) {
	if !validDispatchListSizes(q) {
		return q, ErrInvalid
	}
	if err := normalizeDispatchRepositories(q.Repositories); err != nil {
		return q, err
	}
	if err := normalizeDispatchCriteria(q.AcceptanceCriteria); err != nil {
		return q, err
	}
	dependencies, err := normalizeDispatchDependencies(q.WorkItemID, q.Dependencies)
	if err != nil {
		return q, err
	}
	q.Dependencies = dependencies
	if len(projectDispatchText(q)) > 32<<10 {
		return q, ErrInvalid
	}
	return q, nil
}
func normalizeDispatchRepositories(repositories []string) error {
	for i, v := range repositories {
		repositories[i] = strings.TrimPrefix(v, "repositories/")
	}
	sort.Strings(repositories)
	return validateDispatchRepositoryPaths(repositories)
}
func normalizeDispatchDependencies(workItemID string, dependencies []api.WorkItemDependency) ([]api.WorkItemDependency, error) {
	seen := make(map[string]api.WorkItemDependency, len(dependencies))
	for _, dependency := range dependencies {
		if !validDispatchDependency(workItemID, dependency) {
			return nil, ErrInvalid
		}
		if previous, ok := seen[dependency.WorkItemID]; ok && previous != dependency {
			return nil, ErrInvalid
		}
		seen[dependency.WorkItemID] = dependency
	}
	result := make([]api.WorkItemDependency, 0, len(seen))
	for _, dependency := range seen {
		result = append(result, dependency)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].WorkItemID < result[j].WorkItemID })
	return result, nil
}
func validDispatchDependency(workItemID string, dependency api.WorkItemDependency) bool {
	return dependency.WorkItemID != workItemID && validDispatchField(dependency.WorkItemID) && dependency.OperationRevision != 0 && dependency.RequirementsRevision != 0 && (dependency.Condition == "execution_succeeded" || dependency.Condition == "delivery_accepted")
}
func projectDispatchText(q ProjectThreadDispatchRequest) string {
	text := q.Objective
	if q.Context != "" {
		text += "\n\n背景与范围：\n" + q.Context
	}
	if len(q.AcceptanceCriteria) > 0 {
		text += "\n\n验收标准：\n- " + strings.Join(q.AcceptanceCriteria, "\n- ")
	}
	if len(q.Dependencies) > 0 {
		var dependencies strings.Builder
		dependencies.WriteString("\n\n前置证据（仅表示准入条件已核验，输入文件仍须按背景与范围准备）：")
		for _, dep := range q.Dependencies {
			_, _ = fmt.Fprintf(&dependencies, "\n- workItemId=%s operationRevision=%d requirementsRevision=%d condition=%s", dep.WorkItemID, dep.OperationRevision, dep.RequirementsRevision, dep.Condition)
		}
		dependencies.WriteString("\n独立 worktree 从 Git HEAD 建立，不自动继承主工作树未提交改动。只准备背景中明确授权的已验收输入；输入缺失或版本不符时报告阻塞，不编造测试通过。")
		text += dependencies.String()
	}
	return text
}

func normalizeDispatchModelRef(ref *api.ThreadModelRef) *api.ThreadModelRef {
	if ref != nil && strings.TrimSpace(ref.GatewayID) == "" && strings.TrimSpace(ref.Model) == "" {
		return nil
	}
	return ref
}

func validDispatchListSizes(q ProjectThreadDispatchRequest) bool {
	return len(q.Repositories) <= 64 && len(q.AcceptanceCriteria) > 0 && len(q.AcceptanceCriteria) <= 64
}
