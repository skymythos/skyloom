package projectdispatch

import (
	"fmt"
	"sort"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

// Normalize 规范化稳定业务请求，保留 nil 与显式空仓库集合的区别。
func Normalize(q api.ProjectDispatchRequest) (api.ProjectDispatchRequest, error) {
	q.Title = strings.TrimSpace(q.Title)
	q.Objective = strings.TrimSpace(q.Objective)
	q.Context = strings.TrimSpace(q.Context)
	q.ModelRef = normalizeModelRef(q.ModelRef)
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
func validDispatchIdentity(q api.ProjectDispatchRequest) error {
	if !validDispatchIDs(q) || q.OperationRevision == 0 {
		return ErrInvalid
	}
	return nil
}
func validDispatchContent(q api.ProjectDispatchRequest) error {
	if !validDispatchTextSize(q) || q.Priority < 0 || q.Priority > 100 || len(q.Dependencies) > 64 {
		return ErrInvalid
	}
	if q.RuntimeID != "" && !validRuntime(q.RuntimeID) {
		return ErrInvalid
	}
	if q.ModelRef != nil && !validModel(q.ModelRef) {
		return ErrInvalid
	}
	return nil
}
func validDispatchTextSize(q api.ProjectDispatchRequest) bool {
	return q.Objective != "" && len(q.Objective) <= 32000 && len(q.Context) <= 64000 && len([]rune(q.Title)) <= 160
}
func normalizeDispatchLists(q api.ProjectDispatchRequest) (api.ProjectDispatchRequest, error) {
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
	if len(Text(q)) > 32<<10 {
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
	inheritCount := 0
	for _, dependency := range seen {
		if dependency.InheritBaseline {
			inheritCount++
		}
		result = append(result, dependency)
	}
	if inheritCount > 1 {
		return nil, ErrInvalid
	}
	sort.Slice(result, func(i, j int) bool { return result[i].WorkItemID < result[j].WorkItemID })
	return result, nil
}
func validDispatchDependency(workItemID string, dependency api.WorkItemDependency) bool {
	return dependency.WorkItemID != workItemID && validDispatchField(dependency.WorkItemID) && dependency.OperationRevision != 0 && dependency.RequirementsRevision != 0 && (dependency.Condition == "execution_succeeded" || dependency.Condition == "delivery_accepted")
}

// Text 构造子 Thread 的目标与验收交接文本，不包含权限或执行凭据。
func Text(q api.ProjectDispatchRequest) string {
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
		hasInherit := false
		for _, dep := range q.Dependencies {
			inheritNote := ""
			if dep.InheritBaseline {
				inheritNote = " inheritBaseline=true"
				hasInherit = true
			}
			_, _ = fmt.Fprintf(&dependencies, "\n- workItemId=%s operationRevision=%d requirementsRevision=%d condition=%s%s", dep.WorkItemID, dep.OperationRevision, dep.RequirementsRevision, dep.Condition, inheritNote)
		}
		if hasInherit {
			dependencies.WriteString("\n当前 worktree 已受管继承标记 inheritBaseline=true 的上游交付提交基线，上游只读产物清单与文件位于 inputs/upstream-dependencies.json 及 inputs/upstream/；请基于当前目录实测核实，不编造测试通过。")
		} else {
			dependencies.WriteString("\n独立 worktree 从 Git HEAD 建立，不自动继承主工作树未提交改动。只准备背景中明确授权的已验收输入；输入缺失或版本不符时报告阻塞，不编造测试通过。")
		}
		text += dependencies.String()
	}
	return text
}

func validDispatchListSizes(q api.ProjectDispatchRequest) bool {
	return len(q.Repositories) <= 64 && len(q.AcceptanceCriteria) > 0 && len(q.AcceptanceCriteria) <= 64
}

func validRuntime(runtime string) bool {
	_, ok := agentruntime.Lookup(runtime)
	return ok
}
func normalizeModelRef(ref *api.ThreadModelRef) *api.ThreadModelRef {
	if ref != nil && strings.TrimSpace(ref.GatewayID) == "" && strings.TrimSpace(ref.Model) == "" {
		return nil
	}
	return ref
}
func validModel(ref *api.ThreadModelRef) bool {
	return ref != nil && validDispatchField(ref.GatewayID) && strings.TrimSpace(ref.Model) == ref.Model && ref.Model != "" && len(ref.Model) <= 512 && !strings.ContainsAny(ref.Model, "\x00\r\n")
}
func validDispatchIDs(q api.ProjectDispatchRequest) bool {
	for _, id := range []string{q.WorkspaceID, q.ProjectID, q.ParentConversationID, q.WorkItemID} {
		if !validDispatchField(id) {
			return false
		}
	}
	return true
}
func validDispatchField(id string) bool {
	return id != "" && len(id) <= 200 && strings.TrimSpace(id) == id && !strings.ContainsAny(id, "\x00\r\n")
}

// ValidWorkItemID 校验业务工作身份；它不作为目录或本地资源路径使用。
func ValidWorkItemID(id string) bool { return validDispatchField(id) }
func normalizeDispatchCriteria(criteria []string) error {
	for i, value := range criteria {
		criteria[i] = strings.TrimSpace(value)
		if criteria[i] == "" || len(value) > 8000 {
			return ErrInvalid
		}
	}
	return nil
}
func validateDispatchRepositoryPaths(selected []string) error {
	for i, repository := range selected {
		if !api.ValidRepositoryPath(repository) {
			return ErrInvalid
		}
		for _, previous := range selected[:i] {
			if repository == previous || strings.HasPrefix(repository, previous+"/") || strings.HasPrefix(previous, repository+"/") {
				return ErrInvalid
			}
		}
	}
	return nil
}
