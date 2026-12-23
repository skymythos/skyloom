package v1alpha1

import (
	"fmt"
	"sort"
	"strings"
)

// ValidateArtifactInput 检查一个输入是否来自消费者的严格祖先，不修改调度边。
// dependencies 和 producers 由调用方已检查的节点/输出构造；例如 A→B→C
// 且 producers["A.report"]=A 时，C 可消费该报告，自引用和无路径来源拒绝。
// Task 输入的存在与类型由持有 Task 输入合同的边界另行检查。
func ValidateArtifactInput(dependencies map[string][]string, producers map[string]string, consumer, input string) error {
	if strings.HasPrefix(input, "task.") && len(input) > len("task.") {
		return nil
	}
	producer, exists := producers[input]
	if !exists {
		return fmt.Errorf("worknode %q requires unknown artifact input %q", consumer, input)
	}
	if producer == consumer {
		return fmt.Errorf("worknode %q input %q references itself", consumer, input)
	}
	seen := map[string]bool{consumer: true}
	pending := append([]string(nil), dependencies[consumer]...)
	for len(pending) > 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if seen[id] {
			continue
		}
		seen[id] = true
		if id == producer {
			return nil
		}
		pending = append(pending, dependencies[id]...)
	}
	return fmt.Errorf("worknode %q input %q requires an ancestor producer %q", consumer, input, producer)
}

// ArtifactName 返回执行层唯一产物名，显式路径优先；没有路径时使用节点名限定输出名。
// Manifest 校验与 Runner 转换必须使用同一映射，不能按声明顺序猜测生产者。
func (output StageOutput) ArtifactName(worknodeID string) string {
	if path := strings.TrimSpace(output.Path); path != "" {
		return path
	}
	return worknodeID + "." + output.Name
}

func validateFlowArtifactInputs(flow Flow) error {
	dependencies := make(map[string][]string, len(flow.WorkNodes))
	producers := map[string]string{}
	for _, node := range flow.WorkNodes {
		dependencies[node.ID] = node.DependsOn
		for _, output := range node.Outputs {
			name := output.ArtifactName(node.ID)
			if previous, exists := producers[name]; exists {
				return fmt.Errorf("artifact %q is declared by both %q and %q", name, previous, node.ID)
			}
			producers[name] = node.ID
		}
	}
	for _, node := range flow.WorkNodes {
		ports := make([]string, 0, len(node.Inputs))
		for port := range node.Inputs {
			ports = append(ports, port)
		}
		sort.Strings(ports)
		for _, port := range ports {
			if err := ValidateArtifactInput(dependencies, producers, node.ID, node.Inputs[port].From); err != nil {
				return fmt.Errorf("input port %q: %w", port, err)
			}
		}
	}
	return nil
}
