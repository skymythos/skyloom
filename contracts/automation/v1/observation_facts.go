package automation

import observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"

// LegacyObservationFacts 冻结升级前的节点总量；恢复后新增调用在这个基线上继续累计。
func LegacyObservationFacts(value Run, recorded []observation.Fact) []observation.Fact {
	seen := map[string]bool{}
	for _, f := range recorded {
		if f.Kind == "usage" || f.Kind == "baseline_usage" || f.Kind == "fallback_usage" {
			seen[f.NodeID] = true
		}
	}
	var facts []observation.Fact
	for _, node := range value.Nodes {
		if node.Usage == nil || seen[node.ID] {
			continue
		}
		u := node.Usage
		facts = append(facts, observation.Fact{ID: "baseline/node/" + node.ID, Kind: "baseline_usage", NodeID: node.ID, WorkspaceID: value.WorkspaceID, ExecutionID: value.ID, At: value.CreatedAt, ModelID: node.Model, InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, CostMicros: u.CostMicros, CostKnown: u.CostKnown, UsageKnown: true, CostSource: "legacy_execution"})
	}
	return facts
}
