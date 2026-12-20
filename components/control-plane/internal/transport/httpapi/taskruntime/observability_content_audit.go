package taskruntime

import (
	"context"
	"net/http"
)

type ContentAccessAuditor interface {
	RecordAccess(ctx context.Context, workspaceID, taskID, subjectID string) error
}

func (h *Handler) auditContentAccess(w http.ResponseWriter, r *http.Request, workspaceID, taskID, subjectID string) bool {
	if h.services.ContentAccessAudit == nil {
		return true
	}
	if err := h.services.ContentAccessAudit.RecordAccess(r.Context(), workspaceID, taskID, subjectID); err != nil {
		unavailable(w, r, "observability.content_audit_unavailable", "Content access could not be audited.")
		return false
	}
	return true
}
