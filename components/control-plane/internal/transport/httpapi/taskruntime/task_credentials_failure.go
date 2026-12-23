package taskruntime

import (
	"errors"
	"net/http"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type taskCredentialsRequiredData struct {
	Missing           []taskcontract.CredentialRequirement `json:"missing"`
	ConfigurationLink string                               `json:"configurationLink"`
}

// writeTaskPrerequisiteFailure 统一返回配置缺失的安全提示，保留既有 Git 选择诊断。
func writeTaskPrerequisiteFailure(w http.ResponseWriter, r *http.Request, err error) bool {
	var required *taskcontract.TaskCredentialsRequiredError
	if !errors.As(err, &required) {
		if errors.Is(err, taskcontract.ErrTaskCredentialsRequired) {
			fail(w, r, http.StatusUnprocessableEntity, "task.credentials_required", "The selected connection is unavailable. Reconnect it and retry.")
			return true
		}
		return writeTaskGitFailure(w, r, err)
	}
	response.Failure(w, r, response.Fault{Status: http.StatusUnprocessableEntity, Code: "task.credentials_required", Info: required.Error(), Data: taskCredentialsRequiredData{
		Missing: required.Missing, ConfigurationLink: required.ConfigurationLink,
	}})
	return true
}

func chatProposalFailure(w http.ResponseWriter, r *http.Request, err error) {
	if !writeTaskPrerequisiteFailure(w, r, err) {
		chatFailure(w, r, err)
	}
}

func taskOperationFailure(w http.ResponseWriter, r *http.Request, err error) {
	if writeTaskPrerequisiteFailure(w, r, err) {
		return
	}
	switch {
	case errors.Is(err, taskcontract.ErrTaskNotFound):
		fail(w, r, http.StatusNotFound, "task.not_found", "The Task was not found.")
	case errors.Is(err, taskcontract.ErrStageNotRunning):
		fail(w, r, http.StatusConflict, "worknode.not_running", "The WorkNode is not running.")
	case errors.Is(err, taskcontract.ErrSandboxRouteUnavailable):
		unavailable(w, r, "task.sandbox_unavailable", "The Task Sandbox is temporarily unavailable.")
	case errors.Is(err, taskcontract.ErrStageNotRestartable):
		fail(w, r, http.StatusConflict, "worknode.not_restartable", "The WorkNode is not restartable.")
	case errors.Is(err, taskcontract.ErrStageNotResumable):
		fail(w, r, http.StatusConflict, "worknode.not_resumable", "The WorkNode is not resumable.")
	case errors.Is(err, taskcontract.ErrResumeBlocked):
		fail(w, r, http.StatusConflict, "worknode.resume_blocked", "The resume consistency barrier is blocked.")
	case errors.Is(err, taskcontract.ErrSideEffectConfirmationRequired):
		fail(w, r, http.StatusConflict, "worknode.side_effect_confirmation_required", "External side effects must be confirmed before resume.")
	case errors.Is(err, gitconnector.ErrForbidden), errors.Is(err, taskpolicy.ErrForbidden), errors.Is(err, taskpolicy.ErrOrganizationInactive):
		fail(w, r, http.StatusForbidden, "task.forbidden", "The operation is forbidden.")
	default:
		fail(w, r, http.StatusInternalServerError, "task.operation_failed", "The Task operation failed.")
	}
}
