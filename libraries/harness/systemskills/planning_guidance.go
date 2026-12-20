package systemskills

import "strings"

// PlanningGuidance returns the generated, authoritative Fusion Flow planning
// System Skill. It is intentionally separate from Bundles: planner guidance is
// server-side policy context and must not become a default Sandbox Skill.
func PlanningGuidance() string {
	var text strings.Builder
	text.WriteString("以下 SkyMythos System Skill 包文件已由控制面加载；相对引用仅限这些已加载文件，平台实际 Proposal Schema、工具和授权仍优先。\n")
	for _, file := range builtinPlanningBundle().Files {
		text.WriteString("\n===== ")
		text.WriteString(file.Path)
		text.WriteString(" =====\n")
		text.Write(file.Content)
	}
	return strings.TrimSpace(text.String())
}

// PlanningGuidanceIdentity exposes the authoritative source identity for prompt
// provenance and contract tests without requiring a Marketplace release.
func PlanningGuidanceIdentity() (name, version string) {
	bundle := builtinPlanningBundle()
	return bundle.Name, bundle.Version
}
