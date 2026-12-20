package taskruntime

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type ChatContextService interface {
	CleanContext(context.Context, iam.Principal, workspaceagent.CleanContextRequest) (workspaceagent.ConversationDetail, error)
	ForkConversation(context.Context, iam.Principal, workspaceagent.ForkConversationRequest) (workspaceagent.ConversationDetail, error)
	EditQueuedMessage(context.Context, iam.Principal, workspaceagent.EditQueuedMessageRequest) (workspaceagent.Turn, error)
}

type ChatConversationImportService interface {
	ImportConversation(context.Context, iam.Principal, workspaceagent.ImportConversationRequest) (workspaceagent.ConversationDetail, error)
}

type ChatSidecarService interface {
	SendSidecar(context.Context, iam.Principal, workspaceagent.SidecarSendRequest) (workspaceagent.SidecarSendResult, error)
}

func (h *Handler) chatContextService(w http.ResponseWriter, r *http.Request) (ChatContextService, bool) {
	s, ok := h.services.Chat.(ChatContextService)
	if !ok {
		unavailable(w, r, "chat.unavailable", "Chat service is unavailable.")
	}
	return s, ok
}
func (h *Handler) cleanChatContext(w http.ResponseWriter, r *http.Request) {
	var q workspaceagent.CleanContextRequest
	if !body(w, r, &q) {
		return
	}
	p, ok := workspace(w, r, q.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	s, ok := h.chatContextService(w, r)
	if !ok {
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	q.IdempotencyKey = key
	value, err := s.CleanContext(r.Context(), p, q)
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}
func (h *Handler) forkChatConversation(w http.ResponseWriter, r *http.Request) {
	var q workspaceagent.ForkConversationRequest
	if !body(w, r, &q) {
		return
	}
	p, ok := workspace(w, r, q.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	s, ok := h.chatContextService(w, r)
	if !ok {
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	q.IdempotencyKey = key
	value, err := s.ForkConversation(r.Context(), p, q)
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) importChatConversation(w http.ResponseWriter, r *http.Request) {
	var q workspaceagent.ImportConversationRequest
	if !body(w, r, &q) {
		return
	}
	p, ok := workspace(w, r, q.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	s, ok := h.services.Chat.(ChatConversationImportService)
	if !ok {
		unavailable(w, r, "chat.unavailable", "Chat service is unavailable.")
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	q.IdempotencyKey = key
	value, err := s.ImportConversation(r.Context(), p, q)
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) sendChatSidecar(w http.ResponseWriter, r *http.Request) {
	var q workspaceagent.SidecarSendRequest
	if !body(w, r, &q) {
		return
	}
	p, ok := workspace(w, r, q.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	s, ok := h.services.Chat.(ChatSidecarService)
	if !ok {
		unavailable(w, r, "chat.sidecar_unavailable", "Side chat is unavailable.")
		return
	}
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(65 * time.Minute)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		unavailable(w, r, "chat.sidecar_unavailable", "Side chat is unavailable.")
		return
	}
	value, err := s.SendSidecar(r.Context(), p, q)
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}
func (h *Handler) editChatQueuedMessage(w http.ResponseWriter, r *http.Request) {
	var q workspaceagent.EditQueuedMessageRequest
	if !chatBody(w, r, &q) {
		return
	}
	p, ok := workspace(w, r, q.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	s, ok := h.chatContextService(w, r)
	if !ok {
		return
	}
	value, err := s.EditQueuedMessage(r.Context(), p, q)
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}
