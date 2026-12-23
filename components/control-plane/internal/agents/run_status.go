package agentsservice

// terminalRunStatus reports whether a Run reached a final state.
func terminalRunStatus(status string) bool {
	return status == "succeeded" || status == "failed" || status == "canceled"
}
