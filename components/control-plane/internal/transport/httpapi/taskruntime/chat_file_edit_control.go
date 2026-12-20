package taskruntime

import (
	"context"
	"net/http"
	"strconv"

	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	workspaceedit "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/edit/v1"
)

type chatFileEditController interface {
	GetConversationFileEditControl(context.Context, iam.Principal, workspaceedit.ControlRequest) (workspaceedit.Control, error)
	AcquireConversationFileEditControl(context.Context, iam.Principal, workspaceedit.ControlRequest) (workspaceedit.Control, error)
	RenewConversationFileEditControl(context.Context, iam.Principal, workspaceedit.ControlRequest) (workspaceedit.Control, error)
	ReleaseConversationFileEditControl(context.Context, iam.Principal, workspaceedit.ControlRequest) (workspaceedit.Control, error)
	GetConversationFileEditStatus(context.Context, iam.Principal, workspaceedit.StatusRequest) (workspaceedit.FileEditResult, error)
	ReconcileConversationFileEdit(context.Context, iam.Principal, workspaceedit.ReconcileRequest) (workspaceedit.FileEditResult, error)
}

type controlCall func(chatFileEditController, context.Context, iam.Principal, workspaceedit.ControlRequest) (workspaceedit.Control, error)

func (h *Handler) getConversationFileEditControl(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r,
		decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "conversationId", Required: true},
		decode.Field{Name: "clientId", Required: true}, decode.Field{Name: "grantId"}, decode.Field{Name: "fence"},
	)
	if !ok {
		return
	}
	var fence uint64
	if values.String("fence") != "" {
		parsed, err := strconv.ParseUint(values.String("fence"), 10, 64)
		if err != nil {
			invalid(w, r)
			return
		}
		fence = parsed
	}
	value := workspaceedit.ControlRequest{WorkspaceID: values.String("workspaceId"), ConversationID: values.String("conversationId"), ClientID: values.String("clientId"), GrantID: values.String("grantId"), Fence: fence}
	h.callFileEditControl(w, r, value, func(service chatFileEditController, ctx context.Context, principal iam.Principal, request workspaceedit.ControlRequest) (workspaceedit.Control, error) {
		return service.GetConversationFileEditControl(ctx, principal, request)
	})
}

func (h *Handler) acquireConversationFileEditControl(w http.ResponseWriter, r *http.Request) {
	h.decodeFileEditControl(w, r, func(service chatFileEditController, ctx context.Context, principal iam.Principal, request workspaceedit.ControlRequest) (workspaceedit.Control, error) {
		return service.AcquireConversationFileEditControl(ctx, principal, request)
	})
}

func (h *Handler) renewConversationFileEditControl(w http.ResponseWriter, r *http.Request) {
	h.decodeFileEditControl(w, r, func(service chatFileEditController, ctx context.Context, principal iam.Principal, request workspaceedit.ControlRequest) (workspaceedit.Control, error) {
		return service.RenewConversationFileEditControl(ctx, principal, request)
	})
}

func (h *Handler) releaseConversationFileEditControl(w http.ResponseWriter, r *http.Request) {
	h.decodeFileEditControl(w, r, func(service chatFileEditController, ctx context.Context, principal iam.Principal, request workspaceedit.ControlRequest) (workspaceedit.Control, error) {
		return service.ReleaseConversationFileEditControl(ctx, principal, request)
	})
}

func (h *Handler) decodeFileEditControl(w http.ResponseWriter, r *http.Request, call controlCall) {
	var value workspaceedit.ControlRequest
	if !body(w, r, &value) {
		return
	}
	h.callFileEditControl(w, r, value, func(service chatFileEditController, ctx context.Context, principal iam.Principal, request workspaceedit.ControlRequest) (workspaceedit.Control, error) {
		return call(service, ctx, principal, request)
	})
}

func (h *Handler) callFileEditControl(w http.ResponseWriter, r *http.Request, value workspaceedit.ControlRequest, call func(chatFileEditController, context.Context, iam.Principal, workspaceedit.ControlRequest) (workspaceedit.Control, error)) {
	principal, service, ok := h.fileEditControllerFor(w, r, value.WorkspaceID)
	if !ok {
		return
	}
	result, err := call(service, r.Context(), principal, value)
	if err != nil {
		conversationFileFailure(w, r, err)
		return
	}
	response.OK(w, r, result)
}

func (h *Handler) getConversationFileEditStatus(w http.ResponseWriter, r *http.Request) {
	value, ok := h.fileEditStatusQuery(w, r)
	if !ok {
		return
	}
	principal, service, ok := h.fileEditControllerFor(w, r, value.WorkspaceID)
	if !ok {
		return
	}
	result, err := service.GetConversationFileEditStatus(r.Context(), principal, value)
	writeFileEditResult(w, r, result, err)
}

func (h *Handler) reconcileConversationFileEdit(w http.ResponseWriter, r *http.Request) {
	var value workspaceedit.ReconcileRequest
	if !body(w, r, &value) {
		return
	}
	principal, service, ok := h.fileEditControllerFor(w, r, value.WorkspaceID)
	if !ok {
		return
	}
	result, err := service.ReconcileConversationFileEdit(r.Context(), principal, value)
	writeFileEditResult(w, r, result, err)
}

func (h *Handler) fileEditControllerFor(w http.ResponseWriter, r *http.Request, workspaceID string) (iam.Principal, chatFileEditController, bool) {
	principal, ok := workspace(w, r, workspaceID)
	if !ok || !h.requireChat(w, r) {
		return iam.Principal{}, nil, false
	}
	service, ok := h.services.Chat.(chatFileEditController)
	if !ok {
		conversationFileFailure(w, r, conversationworkspace.ErrUnavailable)
		return iam.Principal{}, nil, false
	}
	return principal, service, true
}

func writeFileEditResult(w http.ResponseWriter, r *http.Request, result workspaceedit.FileEditResult, err error) {
	if err != nil {
		conversationFileFailure(w, r, err)
		return
	}
	response.OK(w, r, result)
}

func (h *Handler) fileEditStatusQuery(w http.ResponseWriter, r *http.Request) (workspaceedit.StatusRequest, bool) {
	values, ok := query(w, r,
		decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "conversationId", Required: true},
		decode.Field{Name: "clientId", Required: true}, decode.Field{Name: "scope", Required: true}, decode.Field{Name: "requestId", Required: true},
	)
	if !ok {
		return workspaceedit.StatusRequest{}, false
	}
	return workspaceedit.StatusRequest{WorkspaceID: values.String("workspaceId"), ConversationID: values.String("conversationId"), ClientID: values.String("clientId"), Scope: values.String("scope"), RequestID: values.String("requestId")}, true
}
