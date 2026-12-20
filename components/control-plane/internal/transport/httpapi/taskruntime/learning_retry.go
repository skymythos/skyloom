package taskruntime

import (
	"errors"
	"net/http"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h *Handler) retryTaskLearning(w http.ResponseWriter, r *http.Request) {
	var request taskRef
	if !body(w, r, &request) {
		return
	}
	if !validTaskRef(request) {
		invalid(w, r)
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	if h.services.Tasks.TaskLearningRetry == nil {
		unavailable(w, r, "task.learning_unavailable", "Task learning retry is unavailable.")
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok {
		return
	}
	err := h.services.Tasks.TaskLearningRetry.RetryTaskLearning(r.Context(), request.WorkspaceID, request.TaskID, principal.SubjectID, key)
	switch {
	case errors.Is(err, taskcontract.ErrTaskNotFound):
		fail(w, r, http.StatusNotFound, "task.not_found", "The Task was not found.")
	case errors.Is(err, taskcontract.ErrTaskLearningNotRetryable):
		fail(w, r, http.StatusConflict, "task.learning_not_retryable", "Task learning is not retryable.")
	case err != nil:
		fail(w, r, http.StatusInternalServerError, "task.learning_retry_failed", "Task learning could not be retried.")
	default:
		response.Accepted(w, r, map[string]bool{"retried": true})
	}
}
