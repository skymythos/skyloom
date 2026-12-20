package automation

import (
	"fmt"
	"sort"
)

// maxApprovers 是一个节点审批人数量的上限。
const maxApprovers = 32

// EffectiveEnvironmentID 返回节点实际使用的环境：先取节点值，再取定义默认值。
func EffectiveEnvironmentID(def Definition, node Node) string {
	if node.EnvironmentID != "" {
		return node.EnvironmentID
	}
	return def.EnvironmentID
}

// EnvironmentIDs 返回定义用到的全部环境 id，去重并排序。
func EnvironmentIDs(def Definition) []string {
	seen := map[string]bool{}
	ids := []string{}
	for _, node := range def.Graph.WorkNodes {
		if id := EffectiveEnvironmentID(def, node); id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// validateApproval 检查节点审批；nil 表示不需要审批。
func validateApproval(a *Approval) error {
	if a == nil {
		return nil
	}
	if a.When != "start" {
		return fmt.Errorf("approval when must be start")
	}
	if len(a.Approvers) > maxApprovers {
		return fmt.Errorf("approval allows at most %d approvers", maxApprovers)
	}
	seen := map[string]bool{}
	for _, id := range a.Approvers {
		if id == "" || seen[id] {
			return fmt.Errorf("approvers must be unique and not empty")
		}
		seen[id] = true
	}
	return nil
}

// validateNodeRuntime 检查节点的环境变量与开始前审批。
func validateNodeRuntime(node Node) error {
	if err := ValidateEnvironment(node.Environment); err != nil {
		return err
	}
	return validateApproval(node.Approval)
}
