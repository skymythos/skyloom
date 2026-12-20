package taskruntime

import (
	"errors"
	"net/http"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
)

// writeTaskGitFailure 统一创建与恢复时的 Git 选择诊断，返回是否已写入响应。
func writeTaskGitFailure(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case errors.Is(err, gitconnector.ErrConnectionAmbiguous):
		fail(w, r, http.StatusConflict, "task.git_connection_ambiguous", "Multiple authorized accounts match this repository. Select the account by name in the Task repository list.")
	case errors.Is(err, gitconnector.ErrNotFound), errors.Is(err, gitconnector.ErrSecretUnavailable):
		fail(w, r, http.StatusUnprocessableEntity, "task.git_credential_unavailable", "No usable Git credential is available for this repository.")
	case errors.Is(err, gitconnector.ErrRevisionConflict):
		fail(w, r, http.StatusConflict, "task.git_revision_conflict", "The Git connector or credential changed; refresh and retry.")
	default:
		return false
	}
	return true
}
