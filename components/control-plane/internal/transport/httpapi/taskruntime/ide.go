package taskruntime

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxaccess "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/access"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/access/ide"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type ideRequest struct {
	WorkspaceID       string `json:"workspaceId"`
	TaskID            string `json:"taskId"`
	RuntimeGeneration int    `json:"runtimeGeneration"`
	WorkNodeID        string `json:"workNodeId"`
	Attempt           int    `json:"attempt"`
	Takeover          bool   `json:"takeover,omitempty"`
	Intent            string `json:"intent,omitempty"`
	Message           string `json:"message,omitempty"`
}

func (request ideRequest) scope() ideaccess.Scope {
	return ideaccess.Scope{WorkspaceID: request.WorkspaceID, TaskID: request.TaskID, RuntimeGeneration: request.RuntimeGeneration, WorkNodeID: request.WorkNodeID, Attempt: request.Attempt}
}

func (h *Handler) acquireIDE(w http.ResponseWriter, r *http.Request) {
	request, principalID, _, ok := h.prepareIDELaunch(w, r)
	if !ok {
		return
	}
	lease, err := h.services.IDE.Acquire(request.scope(), principalID)
	if err != nil {
		ideFailure(w, r, err)
		return
	}
	h.writeIDELease(w, r, lease, true)
}

func (h *Handler) acquireIDEControl(w http.ResponseWriter, r *http.Request) {
	request, principalID, status, ok := h.prepareIDELaunch(w, r)
	if !ok {
		return
	}
	if status != taskcontract.StageRunning {
		ideFailure(w, r, taskcontract.ErrStageNotRunning)
		return
	}
	leaseID, ok := ideLeaseCookie(w, r, request.scope())
	if !ok {
		return
	}
	lease, err := h.services.IDE.AcquireControl(leaseID, principalID, request.Takeover)
	if err != nil {
		ideFailure(w, r, err)
		return
	}
	h.writeIDELease(w, r, lease, false)
}

func (h *Handler) releaseIDEControl(w http.ResponseWriter, r *http.Request) {
	request, principalID, _, ok := h.prepareIDELaunch(w, r)
	if !ok {
		return
	}
	leaseID, ok := ideLeaseCookie(w, r, request.scope())
	if !ok {
		return
	}
	lease, err := h.services.IDE.ReleaseControl(leaseID, principalID)
	if err != nil {
		ideFailure(w, r, err)
		return
	}
	h.writeIDELease(w, r, lease, false)
}

func (h *Handler) sendIDEIntent(w http.ResponseWriter, r *http.Request) {
	request, principalID, status, ok := h.prepareIDE(w, r)
	if !ok {
		return
	}
	if status != taskcontract.StageRunning {
		ideFailure(w, r, taskcontract.ErrStageNotRunning)
		return
	}
	leaseID, ok := ideLeaseCookie(w, r, request.scope())
	if !ok {
		return
	}
	if _, err := h.services.IDE.Validate(request.scope(), leaseID, principalID, true); err != nil {
		ideFailure(w, r, err)
		return
	}
	if !validIDEIntent(request.Intent, request.Message) {
		invalid(w, r)
		return
	}
	var err error
	if h.services.Tasks.IDEIntent != nil {
		err = h.services.Tasks.IDEIntent.ApplyIDEIntent(r.Context(), request.WorkspaceID, request.TaskID, request.WorkNodeID, principalID, request.Intent, request.Message)
	} else if h.services.Tasks.Tasks != nil && request.Intent == "followup" {
		err = h.services.Tasks.Tasks.QueueMessage(context.WithoutCancel(r.Context()), request.WorkspaceID, request.TaskID, request.WorkNodeID, request.Message)
	} else if h.services.Tasks.Tasks != nil && request.Intent == "intervene" {
		err = h.services.Tasks.Tasks.Intervene(r.Context(), request.WorkspaceID, request.TaskID, request.WorkNodeID, request.Message)
	} else {
		err = taskcontract.ErrInvalidStageFile
	}
	if err != nil {
		ideFailure(w, r, err)
		return
	}
	response.Accepted(w, r, map[string]bool{"accepted": true})
}

// prepareIDELaunch 在租约变更前检查签发能力；已有租约的 intent 不依赖网关入口。
func (h *Handler) prepareIDELaunch(w http.ResponseWriter, r *http.Request) (ideRequest, string, taskcontract.StageStatus, bool) {
	request, principalID, status, ok := h.prepareIDE(w, r)
	if !ok {
		return request, principalID, status, false
	}
	if h.services.IDELauncher == nil {
		unavailable(w, r, "agent_ide.unavailable", "Agent IDE access is unavailable.")
		return request, principalID, status, false
	}
	return request, principalID, status, true
}

func (h *Handler) prepareIDE(w http.ResponseWriter, r *http.Request) (ideRequest, string, taskcontract.StageStatus, bool) {
	var request ideRequest
	if !body(w, r, &request) {
		return request, "", "", false
	}
	if strings.TrimSpace(request.WorkspaceID) == "" || strings.TrimSpace(request.TaskID) == "" || strings.TrimSpace(request.WorkNodeID) == "" || request.RuntimeGeneration < 1 || request.Attempt < 1 {
		invalid(w, r)
		return request, "", "", false
	}
	principal, ok := ideMember(w, r, request.WorkspaceID)
	if !ok {
		return request, "", "", false
	}
	if h.services.IDE == nil || h.services.Tasks.Tasks == nil {
		unavailable(w, r, "agent_ide.unavailable", "Agent IDE access is unavailable.")
		return request, "", "", false
	}
	status, err := h.validateIDEAttempt(r.Context(), request.scope())
	if err != nil {
		ideFailure(w, r, err)
		return request, "", "", false
	}
	return request, principal.SubjectID, status, true
}

func (h *Handler) validateIDEAttempt(ctx context.Context, scope ideaccess.Scope) (taskcontract.StageStatus, error) {
	if strings.TrimSpace(scope.WorkspaceID) == "" || strings.TrimSpace(scope.TaskID) == "" || strings.TrimSpace(scope.WorkNodeID) == "" || scope.RuntimeGeneration < 1 || scope.Attempt < 1 {
		return "", ideaccess.ErrInvalid
	}
	snapshot, err := h.services.Tasks.Tasks.Snapshot(ctx, scope.WorkspaceID, scope.TaskID)
	if err != nil {
		return "", err
	}
	if !snapshot.RuntimeAvailable || snapshot.RuntimeGeneration != scope.RuntimeGeneration {
		return "", ideaccess.ErrForbidden
	}
	for _, worknode := range snapshot.WorkNodes {
		if worknode.ID != scope.WorkNodeID {
			continue
		}
		if worknode.Attempt == scope.Attempt {
			return worknode.Status, nil
		}
		for _, attempt := range worknode.Attempts {
			if attempt.Attempt == scope.Attempt {
				return attempt.Status, nil
			}
		}
	}
	return "", taskcontract.ErrTaskNotFound
}

func ideLeaseCookie(w http.ResponseWriter, r *http.Request, scope ideaccess.Scope) (string, bool) {
	cookie, err := r.Cookie(ideaccess.CookieName(scope))
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		fail(w, r, http.StatusUnauthorized, "agent_ide.lease_missing", "The Agent IDE lease is missing or expired.")
		return "", false
	}
	return cookie.Value, true
}

func (h *Handler) writeIDELease(w http.ResponseWriter, r *http.Request, lease ideaccess.Lease, created bool) {
	principal, ok := iam.PrincipalFromContext(r.Context())
	if !ok || principal.SubjectID != lease.UserID {
		ideFailure(w, r, ideaccess.ErrForbidden)
		return
	}
	launch, err := h.services.IDELauncher.IssueIDELaunch(r.Context(), principal, lease.Scope)
	if err != nil {
		ideFailure(w, r, err)
		return
	}
	maxAge := int(time.Until(lease.ExpiresAt).Seconds())
	if maxAge < 0 {
		maxAge = 0
	}
	// #nosec G124 -- Secure defaults to true and only relaxes when FUSION_ALLOW_INSECURE_COOKIE=true on non-HTTPS.
	http.SetCookie(w, &http.Cookie{Name: ideaccess.CookieName(lease.Scope), Value: lease.ID, Path: "/", HttpOnly: true, Secure: iam.ShouldUseSecureCookie(r), SameSite: http.SameSiteLaxMode, Expires: lease.ExpiresAt, MaxAge: maxAge})
	type ideSessionResponse struct {
		LaunchPath    string    `json:"launchPath"`
		Mode          string    `json:"mode"`
		ControlUserID string    `json:"controlUserId"`
		ExpiresAt     time.Time `json:"expiresAt"`
	}
	value := ideSessionResponse{LaunchPath: launch.URL, Mode: lease.Mode, ControlUserID: lease.ControlUser, ExpiresAt: lease.ExpiresAt}
	if created {
		response.Created(w, r, value)
		return
	}
	response.OK(w, r, value)
}

func validIDEIntent(intent, message string) bool {
	switch intent {
	case "stop":
		return true
	case "followup", "intervene":
		return strings.TrimSpace(message) != "" && len(message) <= 4000
	default:
		return false
	}
}

func ideFailure(w http.ResponseWriter, r *http.Request, err error) {
	if writeTaskPrerequisiteFailure(w, r, err) {
		return
	}
	switch {
	case errors.Is(err, ideaccess.ErrInvalid), errors.Is(err, sandboxaccess.ErrInvalidTarget):
		invalid(w, r)
	case errors.Is(err, sandboxaccess.ErrRuntimeUnavailable):
		fail(w, r, http.StatusConflict, "agent_ide.runtime_unavailable", "The requested Agent IDE runtime generation is unavailable.")
	case errors.Is(err, ideaccess.ErrControlHeld):
		fail(w, r, http.StatusConflict, "agent_ide.control_held", "Another user currently controls this WorkNode attempt.")
	case errors.Is(err, ideaccess.ErrLeaseNotFound):
		fail(w, r, http.StatusUnauthorized, "agent_ide.lease_missing", "The Agent IDE lease is missing or expired.")
	case errors.Is(err, ideaccess.ErrForbidden), errors.Is(err, sandboxaccess.ErrForbidden):
		fail(w, r, http.StatusForbidden, "agent_ide.lease_forbidden", "The Agent IDE lease is not valid for this attempt or runtime generation.")
	case errors.Is(err, taskpolicy.ErrForbidden), errors.Is(err, taskpolicy.ErrOrganizationInactive):
		fail(w, r, http.StatusForbidden, "task.forbidden", "The operation is forbidden.")
	case errors.Is(err, taskcontract.ErrTaskNotFound):
		fail(w, r, http.StatusNotFound, "agent_ide.attempt_not_found", "The Task WorkNode attempt was not found.")
	case errors.Is(err, taskcontract.ErrStageNotRunning):
		fail(w, r, http.StatusConflict, "worknode.not_running", "The WorkNode is not running.")
	default:
		fail(w, r, http.StatusInternalServerError, "agent_ide.operation_failed", "The Agent IDE operation failed.")
	}
}
