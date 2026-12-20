package systemskills

import (
	"strings"
	"testing"
)

func TestPlanningGuidanceIsGeneratedFromDedicatedSystemSkill(t *testing.T) {
	name, version := PlanningGuidanceIdentity()
	if name != "skymythos-flow-planning" || version == "" {
		t.Fatalf("planning guidance identity = %q@%q", name, version)
	}
	guidance := PlanningGuidance()
	if !strings.Contains(guidance, "===== SKILL.md =====\n---\nname: skymythos-flow-planning\n") {
		t.Fatalf("planning guidance is not the generated System Skill: %q", guidance)
	}
	for _, required := range []string{"references/fusion-contract.md", "references/examples.md", "WorkNode", "可以交接", "值得分离", "失败不会被当成功"} {
		if !strings.Contains(guidance, required) {
			t.Fatalf("planning guidance omitted %q", required)
		}
	}
	for _, bundle := range Bundles() {
		if bundle.Name == name {
			t.Fatalf("planner-only guidance %q was materialized as a default bundle", name)
		}
	}
}
