package taskruntime

import (
	"context"
	"net/http"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/rbac"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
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

func (h *Handler) canReadObservabilityContent(r *http.Request, principal iam.Principal, workspaceID, taskID string) bool {
	if principalIsWorkspaceAdmin(principal, workspaceID) || authz.HasWorkspaceGrant(r.Context(), workspaceID, rbac.PermObservabilityContentReadAny) {
		return true
	}
	authorizer := h.services.Authorizer
	if authorizer != nil {
		if dec, err := authorizer.Evaluate(r.Context(), rbac.CheckRequest{
			Principal:  principal,
			Scope:      rbac.Scope{Type: rbac.ScopeWorkspace, WorkspaceID: workspaceID},
			Permission: rbac.PermObservabilityContentReadAny,
		}); err == nil && dec.Allowed {
			return true
		}
		if h.isObservabilityOwner(r, principal.SubjectID, workspaceID, taskID) {
			if dec, err := authorizer.Evaluate(r.Context(), rbac.CheckRequest{
				Principal:  principal,
				Scope:      rbac.Scope{Type: rbac.ScopeWorkspace, WorkspaceID: workspaceID},
				Permission: rbac.PermObservabilityContentReadOwn,
				Resource:   rbac.ResourceAttrs{OwnerUserID: principal.SubjectID},
			}); err == nil && dec.Allowed {
				return true
			}
			return false
		}
		return false
	}
	return h.isObservabilityOwner(r, principal.SubjectID, workspaceID, taskID)
}

func (h *Handler) isObservabilityOwner(r *http.Request, userID, workspaceID, taskID string) bool {
	if h.services.Tasks.ObservabilityRuns != nil {
		if run, err := h.services.Tasks.ObservabilityRuns.ResolveObservabilityRunByTask(r.Context(), workspaceID, taskID); err == nil && run.OwnerUserID != "" {
			return run.OwnerUserID == userID
		}
	}
	if h.services.Tasks.Tasks != nil {
		if snapshot, err := h.services.Tasks.Tasks.Snapshot(r.Context(), workspaceID, taskID); err == nil {
			return snapshot.CreatedByUserID != "" && snapshot.CreatedByUserID == userID
		}
	}
	return false
}
