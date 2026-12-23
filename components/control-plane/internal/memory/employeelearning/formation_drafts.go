package employeelearning

import (
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
)

func hasExecutableEntries(entries []employee.Experience) bool {
	for _, entry := range entries {
		if entry.Executable != nil {
			return true
		}
	}
	return false
}

func hasDraftArtifacts(artifacts []Artifact) bool {
	for _, artifact := range artifacts {
		if artifact.IsDraft {
			return true
		}
	}
	return false
}
