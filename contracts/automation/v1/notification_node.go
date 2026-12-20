package automation

import (
	"fmt"
	"slices"
)

// ExecutionNode 只在执行时补齐通知协议，冻结的作者配置保持原样。
func ExecutionNode(def Definition, node Node) (Node, error) {
	if !def.NotifyOnProgressOnly {
		return node, nil
	}
	for _, edge := range def.Graph.Edges {
		if edge.Source == node.ID {
			return node, nil
		}
	}
	node.implicitFiles = len(node.Outputs) == 0
	node.Outputs = append([]Field(nil), EffectiveOutputs(node)...)
	for _, required := range []Field{{Name: ResultField, Type: "string", Required: true}, {Name: "notify", Type: "boolean", Required: true}} {
		i := slices.IndexFunc(node.Outputs, func(field Field) bool { return field.Name == required.Name })
		if i < 0 {
			node.Outputs = append(node.Outputs, required)
			continue
		}
		if node.Outputs[i].Type != required.Type {
			return node, fmt.Errorf("WorkNode %q: progress notifications require %s to be %s", node.ID, required.Name, required.Type)
		}
		node.Outputs[i].Required = true
	}
	if err := validateFields(node.Outputs); err != nil {
		return node, err
	}
	node.Prompt += "\n\nNotification policy: set notify=false only after completing the requested work with no substantive new progress or deliverable. An existing PR or a routine report alone is not new progress. Set notify=true for new progress, incomplete checks, errors or uncertainty. Put a concise conclusion and relevant links in result. The final JSON response is a platform requirement and overrides conflicting requests for a plain sentence or Markdown. Preserve the requested format of report files, the task scope and all other output fields."
	return node, nil
}
