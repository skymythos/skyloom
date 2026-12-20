package agentsservice

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// TrialScope 约束单步或子图试运行范围；nil 表示按完整草稿运行。
type TrialScope struct {
	UpstreamValues  map[string]automation.Values `json:"upstreamValues,omitempty"`
	TargetNodeID    string                       `json:"targetNodeId"`
	IncludeUpstream bool                         `json:"includeUpstream,omitempty"`
	UpstreamOutputs map[string]string            `json:"upstreamOutputs,omitempty"`
}

func validateTrialScope(def automation.Definition, scope *TrialScope) (map[string]bool, error) {
	if scope == nil {
		return nil, nil
	}
	if !validScopeTarget(def.Graph, scope) {
		return nil, ErrInvalid
	}
	ancestors, ok := ancestorClosure(def.Graph, scope.TargetNodeID)
	if !ok || !allUpstreamKeysValid(scope.UpstreamOutputs, ancestors) || !allUpstreamKeysValid(scope.UpstreamValues, ancestors) ||
		len(scope.UpstreamValues) != 0 && def.AuthoringVersion != automation.ManagedAgentAuthoring {
		return nil, ErrInvalid
	}
	return ancestors, nil
}

func validScopeTarget(graph automation.Graph, scope *TrialScope) bool {
	targetID := strings.TrimSpace(scope.TargetNodeID)
	if targetID == "" || len(targetID) > 100 || targetID != scope.TargetNodeID {
		return false
	}
	if !hasWorkNode(graph, targetID) || len(scope.UpstreamOutputs)+len(scope.UpstreamValues) > 64 {
		return false
	}
	return !scope.IncludeUpstream || len(scope.UpstreamOutputs)+len(scope.UpstreamValues) == 0
}

func allUpstreamKeysValid[T any](outputs map[string]T, ancestors map[string]bool) bool {
	for upstreamID := range outputs {
		if !ancestors[upstreamID] {
			return false
		}
	}
	return true
}

func hasWorkNode(graph automation.Graph, nodeID string) bool {
	return slices.ContainsFunc(graph.WorkNodes, func(node automation.Node) bool {
		return node.ID == nodeID
	})
}

func buildParentMap(edges []automation.Edge) (map[string][]string, bool) {
	parents := make(map[string][]string, len(edges))
	for _, edge := range edges {
		if edge.Source == edge.Target {
			return nil, false
		}
		parents[edge.Target] = append(parents[edge.Target], edge.Source)
	}
	return parents, true
}

func ancestorClosure(graph automation.Graph, targetID string) (map[string]bool, bool) {
	parents, ok := buildParentMap(graph.Edges)
	if !ok {
		return nil, false
	}
	state := make(map[string]int) // 1 = visiting, 2 = done
	ancestors := make(map[string]bool)
	var visit func(string) bool
	visit = func(nodeID string) bool {
		state[nodeID] = 1
		for _, parentID := range parents[nodeID] {
			if state[parentID] == 1 {
				return false
			}
			if state[parentID] == 0 && !visit(parentID) {
				return false
			}
			ancestors[parentID] = true
		}
		state[nodeID] = 2
		return true
	}
	if !visit(targetID) {
		return nil, false
	}
	return ancestors, true
}

func applyTrialScope(def automation.Definition, inputs map[string]any, scope *TrialScope) (automation.Definition, map[string]any, error) {
	if scope == nil {
		return def, inputs, nil
	}
	ancestors, err := validateTrialScope(def, scope)
	if err != nil {
		return automation.Definition{}, nil, err
	}
	if stateInputSupplied(def, inputs) {
		return automation.Definition{}, nil, ErrInvalid
	}
	if err := automation.ValidateParameters(def.Graph, inputs); err != nil {
		return automation.Definition{}, nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	if scope.IncludeUpstream {
		sliced := sliceSubgraphDefinition(def, scope.TargetNodeID, ancestors)
		return sliced, projectInputsForGraph(sliced.Graph, inputs), nil
	}
	if def.AuthoringVersion == automation.ManagedAgentAuthoring {
		return isolateManagedNode(def, inputs, scope)
	}
	isolated, pinned := isolateSingleNodeDefinition(def, scope.TargetNodeID, scope.UpstreamOutputs)
	return isolated, mergeScopedInputs(projectInputsForGraph(isolated.Graph, inputs), pinned), nil
}

func sliceSubgraphDefinition(def automation.Definition, targetID string, ancestors map[string]bool) automation.Definition {
	keep := maps.Clone(ancestors)
	keep[targetID] = true
	slicedNodes := make([]automation.Node, 0, len(keep))
	for _, node := range def.Graph.WorkNodes {
		if keep[node.ID] {
			slicedNodes = append(slicedNodes, node)
		}
	}
	slicedEdges := make([]automation.Edge, 0, len(def.Graph.Edges))
	for _, edge := range def.Graph.Edges {
		if keep[edge.Source] && keep[edge.Target] {
			slicedEdges = append(slicedEdges, edge)
		}
	}
	def.Graph = automation.Graph{WorkNodes: slicedNodes, Edges: slicedEdges}
	if automation.ValidateStateBinding(def) != nil {
		def.State = nil
	}
	return def
}

func isolateSingleNodeDefinition(def automation.Definition, targetID string, upstreamOutputs map[string]string) (automation.Definition, map[string]any) {
	var target automation.Node
	for _, node := range def.Graph.WorkNodes {
		if node.ID == targetID {
			target = node
			break
		}
	}
	rewrittenInputs := make([]automation.Field, 0, len(target.Inputs))
	pinned := make(map[string]any)
	for _, field := range target.Inputs {
		parts := strings.Split(field.Source, ":")
		if len(parts) == 3 && parts[0] == "worknode" {
			if parts[2] != "result" {
				continue
			}
			field.Required = false
			field.Source = "task:" + field.Name
			if val, ok := upstreamOutputs[parts[1]]; ok {
				pinned[field.Name] = val
			}
		}
		rewrittenInputs = append(rewrittenInputs, field)
	}
	target.Inputs = rewrittenInputs
	def.Graph = automation.Graph{WorkNodes: []automation.Node{target}}
	if automation.ValidateStateBinding(def) != nil {
		def.State = nil
	}
	return def, pinned
}

func isolateManagedNode(def automation.Definition, inputs automation.Values, scope *TrialScope) (automation.Definition, automation.Values, error) {
	def = sliceSubgraphDefinition(def, scope.TargetNodeID, map[string]bool{})
	node := &def.Graph.WorkNodes[0]
	node.Inputs = slices.Clone(node.Inputs)
	values := projectInputsForGraph(def.Graph, inputs)
	keys := map[string]bool{}
	for _, field := range automation.ParameterFields(def.Graph) {
		keys[field.Name] = true
	}
	pinned := automation.Values{}
	next := 0
	for i, field := range node.Inputs {
		parts := strings.Split(field.Source, ":")
		if len(parts) != 3 || parts[0] != "worknode" {
			continue
		}
		value, supplied, err := scope.trialUpstreamValue(node.ID, field, parts[1], parts[2])
		if err != nil {
			return automation.Definition{}, nil, err
		}
		var name string
		for {
			next++
			name = fmt.Sprintf("trial-input-%d", next)
			if !keys[name] {
				break
			}
		}
		node.Inputs[i].Source = "task:" + name
		if supplied {
			pinned[name] = value
		}
	}
	return def, mergeScopedInputs(values, pinned), nil
}

func (scope *TrialScope) trialUpstreamValue(nodeID string, field automation.Field, sourceNode, output string) (any, bool, error) {
	value, supplied := scope.UpstreamValues[sourceNode][output]
	if !supplied && output == "result" {
		if text, ok := scope.UpstreamOutputs[sourceNode]; ok {
			value, supplied = text, true
		}
	}
	if field.Required && !supplied {
		return nil, false, refuse("trial_upstream_value_required", nodeID, field.Name)
	}
	if supplied && !automation.MatchesFieldType(field.Type, value) {
		return nil, false, refuse("trial_upstream_value_type", nodeID, field.Name)
	}
	return value, supplied, nil
}

func projectInputsForGraph(graph automation.Graph, inputs map[string]any) map[string]any {
	if len(inputs) == 0 {
		return nil
	}
	allowedFields := automation.ParameterFields(graph)
	projected := make(map[string]any, len(allowedFields))
	for _, field := range allowedFields {
		if val, ok := inputs[field.Name]; ok {
			projected[field.Name] = val
		}
	}
	return projected
}

func mergeScopedInputs(base, pinned map[string]any) map[string]any {
	if len(base) == 0 && len(pinned) == 0 {
		return nil
	}
	merged := maps.Clone(base)
	if merged == nil {
		merged = make(map[string]any, len(pinned))
	}
	maps.Copy(merged, pinned)
	return merged
}
