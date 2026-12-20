package flowplanner

import "github.com/SkyMythos-ai/fusion-harness/libraries/harness/systemskills"

// planningGuidance keeps the planner's system context tied to the generated
// System Skill source, rather than duplicating a second planning specification.
// The caller decides which governed planning phase receives this guidance.
func planningGuidance() string {
	return systemskills.PlanningGuidance()
}
