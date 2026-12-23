package workspaceagent

// WorkMode controls how the native Agent Session approaches a Turn. It is
// independent from ActionMode, which continues to govern mutation approval.
type WorkMode string

const (
	WorkModeDefault WorkMode = "default"
	WorkModePlan    WorkMode = "plan"
)

func ValidWorkMode(mode WorkMode) bool { return mode == WorkModeDefault || mode == WorkModePlan }

func normalizedWorkMode(mode WorkMode) WorkMode {
	if mode == "" {
		return WorkModeDefault
	}
	return mode
}
