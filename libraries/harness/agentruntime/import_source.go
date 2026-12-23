package agentruntime

func ValidImportSource(source string) bool {
	switch source {
	case "", "codex", "claude":
		return true
	default:
		return false
	}
}
