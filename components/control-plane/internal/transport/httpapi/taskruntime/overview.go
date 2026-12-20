package taskruntime

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/taskqueue"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type OverviewReader interface {
	ReadWorkOverview(context.Context, identity.Principal, taskqueue.OverviewQuery) (taskqueue.Overview, error)
}

func (h *Handler) workOverview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "page"}, decode.Field{Name: "size"}, decode.Field{Name: "query"}, decode.Field{Name: "status"}, decode.Field{Name: "projectId"}, decode.Field{Name: "from", Required: true}, decode.Field{Name: "to", Required: true})
	if !ok {
		return
	}
	pagination, err := values.Pagination()
	if err != nil {
		invalid(w, r)
		return
	}
	from, err := time.Parse(time.RFC3339, values.String("from"))
	if err != nil {
		invalid(w, r)
		return
	}
	to, err := time.Parse(time.RFC3339, values.String("to"))
	if err != nil {
		invalid(w, r)
		return
	}
	q := taskqueue.OverviewQuery{Query: taskqueue.Query{WorkspaceID: values.String("workspaceId"), Page: pagination.Page, Size: pagination.Size, Query: values.String("query"), Status: values.String("status")}, ProjectID: values.String("projectId"), From: from, To: to}
	if !q.Valid() {
		invalid(w, r)
		return
	}
	p, ok := workspace(w, r, q.WorkspaceID)
	if !ok {
		return
	}
	if h.services.Overview == nil {
		unavailable(w, r, "work.overview_unavailable", "Work overview is unavailable.")
		return
	}
	result, err := h.services.Overview.ReadWorkOverview(r.Context(), p, q)
	if errors.Is(err, collaborationrun.ErrForbidden) {
		fail(w, r, http.StatusForbidden, "work.forbidden", "Work access is forbidden.")
		return
	}
	if err != nil {
		fail(w, r, http.StatusInternalServerError, "work.overview_failed", "Work overview could not be read.")
		return
	}
	response.OK(w, r, result)
}
