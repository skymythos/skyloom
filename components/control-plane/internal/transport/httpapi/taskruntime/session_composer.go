package taskruntime

import (
	"context"
	"errors"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	"net/http"
)

func (h *Handler) sessionComposerService(w http.ResponseWriter, r *http.Request) (taskcontract.SessionComposerService, bool) {
	service, ok := h.services.Tasks.Tasks.(taskcontract.SessionComposerService)
	if !ok {
		unavailable(w, r, "session.composer_unavailable", "当前运行环境不支持会话配置和队列管理。")
	}
	return service, ok
}

func (h *Handler) readSessionComposer(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "taskId", Required: true}, decode.Field{Name: "workNodeId", Required: true}, decode.Field{Name: "sessionId"}, decode.Field{Name: "kind", Required: true}, decode.Field{Name: "gatewayId"}, decode.Field{Name: "model"})
	if !ok {
		return
	}
	p, ok := workspace(w, r, values.String("workspaceId"))
	if !ok {
		return
	}
	service, ok := h.sessionComposerService(w, r)
	if !ok {
		return
	}
	q := taskcontract.SessionComposerQuery{WorkspaceID: values.String("workspaceId"), TaskID: values.String("taskId"), WorkNodeID: values.String("workNodeId"), SessionID: values.String("sessionId"), Kind: values.String("kind")}
	if q.Kind != "queue" && q.Kind != "configuration" {
		invalid(w, r)
		return
	}
	if values.String("gatewayId") != "" || values.String("model") != "" {
		q.ModelRef = &taskcontract.ModelRef{GatewayID: values.String("gatewayId"), Model: values.String("model")}
	}
	value, err := service.ReadSessionComposer(r.Context(), p, q)
	if err != nil {
		sessionComposerFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) controlSessionQueue(w http.ResponseWriter, r *http.Request) {
	var q taskcontract.SessionComposerControl
	h.sessionComposerOperation(w, r, &q, func() string { return q.WorkspaceID }, false, func(ctx context.Context, service taskcontract.SessionComposerService, p iam.Principal) (any, error) {
		return service.ControlSessionQueue(ctx, p, q)
	})
}
func (h *Handler) sendSessionComposer(w http.ResponseWriter, r *http.Request) {
	var q taskcontract.SessionComposerMessage
	h.sessionComposerOperation(w, r, &q, func() string { return q.WorkspaceID }, true, func(ctx context.Context, service taskcontract.SessionComposerService, p iam.Principal) (any, error) {
		return service.SendComposerMessage(ctx, p, q)
	})
}
func (h *Handler) sessionComposerOperation(w http.ResponseWriter, r *http.Request, input any, workspaceID func() string, accepted bool, call func(context.Context, taskcontract.SessionComposerService, iam.Principal) (any, error)) {
	if !body(w, r, input) {
		return
	}
	p, ok := workspace(w, r, workspaceID())
	if !ok {
		return
	}
	service, ok := h.sessionComposerService(w, r)
	if !ok {
		return
	}
	value, err := call(r.Context(), service, p)
	if err != nil {
		sessionComposerFailure(w, r, err)
		return
	}
	if accepted {
		response.Accepted(w, r, value)
		return
	}
	response.OK(w, r, value)
}

func sessionComposerFailure(w http.ResponseWriter, r *http.Request, err error) {
	// Queue and native configuration errors must not expose remote diagnostics.
	switch {
	case errors.Is(err, taskcontract.ErrTaskNotFound):
		fail(w, r, http.StatusNotFound, "task.not_found", "The Task was not found.")
	case errors.Is(err, taskpolicy.ErrForbidden), errors.Is(err, workspaceagent.ErrForbidden):
		fail(w, r, http.StatusForbidden, "task.forbidden", "The operation is forbidden.")
	case errors.Is(err, workspaceagent.ErrInvalid):
		invalid(w, r)
	case errors.Is(err, taskcontract.ErrSessionChanged), errors.Is(err, taskcontract.ErrSessionModelUnavailable), errors.Is(err, workspaceagent.ErrCapabilityUnavailable):
		fail(w, r, http.StatusConflict, "session.composer_changed", "The session or capability changed. Refresh and retry.")
	case errors.Is(err, taskcontract.ErrSessionContinuationUnavailable), errors.Is(err, runnerport.ErrSessionContinuationUnavailable):
		fail(w, r, http.StatusConflict, "session.continuation_unavailable", "The current runtime or session does not support native composer configuration or queue management.")
	default:
		taskModelFailure(w, r, err)
	}
}
