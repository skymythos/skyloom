package taskruntime

import (
	"errors"
	"net/http"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	taskworkspace "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
)

func (h *Handler) taskWorkspace(w http.ResponseWriter, r *http.Request) {
	var value taskworkspace.Request
	if decode.JSONBody(r, &value, 12<<20) != nil || !value.Valid() {
		invalid(w, r)
		return
	}
	principal, ok := workspace(w, r, value.Target.WorkspaceID)
	if !ok {
		return
	}
	if h.services.Tasks.Workspace == nil {
		unavailable(w, r, "task_workspace.unavailable", "Task workspace is unavailable.")
		return
	}
	result, err := h.services.Tasks.Workspace.TaskWorkspace(r.Context(), principal, value)
	if err != nil {
		taskWorkspaceFailure(w, r, err)
		return
	}
	response.OK(w, r, result)
}

func taskWorkspaceFailure(w http.ResponseWriter, r *http.Request, err error) {
	if edit, ok := errors.AsType[*runnerport.TaskWorkspaceError](err); ok {
		status := http.StatusConflict
		switch edit.Code {
		case "invalid":
			status = http.StatusBadRequest
		case "not_found":
			status = http.StatusNotFound
		case "forbidden":
			status = http.StatusForbidden
		case "unavailable":
			status = http.StatusServiceUnavailable
		}
		fail(w, r, status, "task_workspace."+edit.Code, "Task workspace request could not be completed.")
		return
	}
	if errors.Is(err, runnerport.ErrInvalidRequest) {
		invalid(w, r)
		return
	}
	if errors.Is(err, taskpolicy.ErrForbidden) {
		fail(w, r, http.StatusForbidden, "task_workspace.forbidden", "Task workspace access is forbidden.")
		return
	}
	if errors.Is(err, taskcontract.ErrSessionContinuationUnavailable) || errors.Is(err, runnerport.ErrSessionContinuationUnavailable) || errors.Is(err, taskpolicy.ErrUnavailable) || errors.Is(err, executioncore.ErrTargetUnavailable) {
		unavailable(w, r, "task_workspace.unavailable", "Task workspace is unavailable.")
		return
	}
	taskReadFailure(w, r, err, "task_workspace.unavailable", "Task workspace is unavailable.")
}
