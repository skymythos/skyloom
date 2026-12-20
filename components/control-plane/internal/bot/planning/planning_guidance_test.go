package flowplanner

import (
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"
)

func TestPlanningGuidanceUsesGeneratedSystemSkillSource(t *testing.T) {
	got, want := planningGuidance(), systemskills.PlanningGuidance()
	if got != want || got == "" {
		t.Fatalf("planning guidance must forward generated System Skill")
	}
	if !strings.Contains(got, "SkyMythos Flow 智能编排") {
		t.Fatalf("planning guidance omitted Flow planning contract: %q", got)
	}
}
