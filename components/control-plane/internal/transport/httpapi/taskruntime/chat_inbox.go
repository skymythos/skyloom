package taskruntime

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type chatInboxReader interface {
	ListInbox(context.Context, iam.Principal, string, api.InboxQuery) (workspaceagent.NativeInboxPage, error)
}

func (h *Handler) listChatInbox(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "limit"}, decode.Field{Name: "cursor"}, decode.Field{Name: "itemIds"}, decode.Field{Name: "source"}, decode.Field{Name: "kind"})
	if !ok {
		return
	}
	p, ok := workspace(w, r, values.String("workspaceId"))
	if !ok || !h.requireChat(w, r) {
		return
	}
	q, err := chatInboxQuery(values)
	if err != nil {
		invalid(w, r)
		return
	}
	service, ok := h.services.Chat.(chatInboxReader)
	if !ok {
		unavailable(w, r, "chat.inbox_unavailable", "原生待办暂不可用。")
		return
	}
	page, err := service.ListInbox(r.Context(), p, values.String("workspaceId"), q)
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Add("Vary", "X-Fusion-Machine-ID")
	if page.SnapshotVersion != "" && q.Source == "skybot" && len(q.ItemIDs) == 0 &&
		len(page.Sources) == 1 && page.Sources[0].Source == "skybot" && page.Sources[0].Status == "ready" {
		machine := r.Header.Get("X-Fusion-Machine-ID")
		workspaceID := values.String("workspaceId")
		w.Header().Set("X-Fusion-Inbox-Revision", response.InboxDigest("skybot-v1", p.SubjectID, workspaceID, machine, q.Kind, page.SnapshotVersion))
		view := page
		view.AsOf = time.Time{}
		if response.InboxNotModified(w, r, response.InboxDigest("skybot-page-v1", p.SubjectID, workspaceID, machine, q, view)) {
			return
		}
	}
	response.OK(w, r, page)
}

func chatInboxQuery(values decode.Values) (api.InboxQuery, error) {
	q := api.InboxQuery{Limit: 50, Source: values.String("source"), Kind: values.String("kind")}
	var err error
	if limit := values.String("limit"); limit != "" {
		q.Limit, err = strconv.Atoi(limit)
		if err != nil {
			return api.InboxQuery{}, workspaceagent.ErrInvalid
		}
	}
	q.Before, err = workspaceagent.ParseInboxCursor(values.String("cursor"))
	if err != nil {
		return api.InboxQuery{}, workspaceagent.ErrInvalid
	}
	if ids := values.String("itemIds"); ids != "" {
		q.ItemIDs = strings.Split(ids, ",")
	}
	if !q.Valid() {
		return api.InboxQuery{}, workspaceagent.ErrInvalid
	}
	return q, nil
}
