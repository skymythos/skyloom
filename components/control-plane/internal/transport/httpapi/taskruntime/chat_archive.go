package taskruntime

import (
	"context"
	"net/http"
	"strings"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func parseOptionalArchivedQuery(raw string) (bool, bool) {
	switch strings.TrimSpace(raw) {
	case "", "false":
		return false, true
	case "true":
		return true, true
	default:
		return false, false
	}
}

func readArchivedConversationPage(ctx context.Context, service ChatService, principal identity.Principal, workspace string, kind workspaceagent.ConversationType, query decode.Page) (workspaceagent.ConversationPage, error) {
	if query.Page < 1 || query.Size < 1 || query.Page-1 > (int(^uint(0)>>1)-query.Size)/query.Size {
		return workspaceagent.ConversationPage{}, workspaceagent.ErrInvalid
	}
	if kind == workspaceagent.ConversationTypeAssistantChat {
		return workspaceagent.ConversationPage{Items: []workspaceagent.Conversation{}, Total: 0}, nil
	}
	if kind != "" && kind != workspaceagent.ConversationTypeAgentSession {
		return workspaceagent.ConversationPage{}, workspaceagent.ErrInvalid
	}
	reader, ok := service.(chatConversationArchiveService)
	if !ok {
		return workspaceagent.ConversationPage{}, workspaceagent.ErrCapabilityUnavailable
	}
	return reader.ListArchivedConversationsPage(ctx, principal, workspace, query.Page, query.Size)
}

func (h *Handler) decodeArchiveRequest(w http.ResponseWriter, r *http.Request) (workspaceagent.ArchiveConversationRequest, identity.Principal, chatConversationArchiveService, bool) {
	var req workspaceagent.ArchiveConversationRequest
	if !body(w, r, &req) {
		return req, identity.Principal{}, nil, false
	}
	principal, ok := workspace(w, r, req.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return req, principal, nil, false
	}
	archiveSvc, ok := h.services.Chat.(chatConversationArchiveService)
	if !ok {
		unavailable(w, r, "chat.unavailable", "Chat service is unavailable.")
		return req, principal, nil, false
	}
	return req, principal, archiveSvc, true
}

func (h *Handler) archiveConversation(w http.ResponseWriter, r *http.Request) {
	req, principal, archiveSvc, ok := h.decodeArchiveRequest(w, r)
	if !ok {
		return
	}
	updated, err := archiveSvc.ArchiveConversation(r.Context(), principal, req)
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, updated)
}
