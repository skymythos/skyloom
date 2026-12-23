package roleimhttp

import (
	"context"
	"errors"
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type RunControl struct {
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
	RootID         string `json:"rootId"`
	Revision       int64  `json:"revision"`
	Action         string `json:"action"`
}
type Runs interface {
	ListRuns(context.Context, identity.Principal, string, string) ([]collaborationrun.RunStatus, error)
	ControlRun(context.Context, identity.Principal, RunControl) error
}
type RunsHandler struct{ runs Runs }

func NewRuns(runs Runs) *RunsHandler { return &RunsHandler{runs: runs} }
func (h *RunsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, err := authz.Principal(r.Context())
	if err != nil {
		ingressFail(w, r, http.StatusUnauthorized, "auth.unauthenticated")
		return
	}
	var workspace, conversation string
	if r.Method == http.MethodGet {
		q, e := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}, {Name: "conversationId", Required: true}}})
		if e != nil {
			runError(w, r, collaborationrun.ErrInvalid)
			return
		}
		workspace, conversation = q.String("workspaceId"), q.String("conversationId")
	} else if r.Method == http.MethodPost {
		var q RunControl
		if decode.JSONBody(r, &q, maxBodyBytes) != nil || q.RootID == "" || q.Revision < 1 || q.WorkspaceID == "" || q.ConversationID == "" || (q.Action != "pause" && q.Action != "resume" && q.Action != "cancel") {
			runError(w, r, collaborationrun.ErrInvalid)
			return
		}
		if err = h.runs.ControlRun(r.Context(), p, q); err != nil {
			runError(w, r, err)
			return
		}
		workspace, conversation = q.WorkspaceID, q.ConversationID
	} else {
		ingressFail(w, r, http.StatusMethodNotAllowed, "http.method_not_allowed")
		return
	}
	v, err := h.runs.ListRuns(r.Context(), p, workspace, conversation)
	if err != nil {
		runError(w, r, err)
		return
	}
	response.OK(w, r, v)
}
func runError(w http.ResponseWriter, r *http.Request, err error) {
	status, code := http.StatusServiceUnavailable, "role_run.unavailable"
	switch {
	case errors.Is(err, collaborationrun.ErrForbidden), errors.Is(err, collaborationrun.ErrNotFound):
		status, code = http.StatusForbidden, "role_run.forbidden"
	case errors.Is(err, collaborationrun.ErrInvalid):
		status, code = http.StatusBadRequest, "role_run.invalid"
	case errors.Is(err, collaborationrun.ErrConflict), errors.Is(err, collaborationrun.ErrIdempotencyConflict), errors.Is(err, collaborationrun.ErrRootNotActive), errors.Is(err, collaborationrun.ErrDeadlineExceeded):
		status, code = http.StatusConflict, "role_run.conflict"
	}
	ingressFail(w, r, status, code)
}
