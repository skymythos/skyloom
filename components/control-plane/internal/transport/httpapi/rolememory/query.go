package rolememoryhttp

import (
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	rolememory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/role"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/memoryquery"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h *Handler) entriesPage(w http.ResponseWriter, r *http.Request, p identity.Principal) {
	query, values, err := memoryquery.Decode(r, decode.Field{Name: "agentId", Required: true}, decode.Field{Name: "kind", Required: true}, decode.Field{Name: "workspaceId"}, decode.Field{Name: "conversationId"})
	if err != nil {
		failure(w, r, rolememory.ErrInvalid)
		return
	}
	scope, err := h.scopes.ResolveMemorySelection(r.Context(), p, rolememory.Selection{AgentID: values.String("agentId"), Kind: rolememory.EntryKind(values.String("kind")), WorkspaceID: values.String("workspaceId"), ConversationID: values.String("conversationId")})
	if err != nil {
		failure(w, r, err)
		return
	}
	page, err := h.store.Page(r.Context(), p, scope, query)
	if err != nil {
		failure(w, r, err)
		return
	}
	response.OK(w, r, page)
}
