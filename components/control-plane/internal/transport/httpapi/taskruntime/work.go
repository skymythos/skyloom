package taskruntime

import (
	"context"
	"errors"
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/nativereport"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type WorkReader interface {
	ListWorks(context.Context, identity.Principal, nativereport.ListQuery) (nativereport.Page, error)
}

func (h *Handler) listWorks(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "page"}, decode.Field{Name: "size"}, decode.Field{Name: "query"}, decode.Field{Name: "state"})
	if !ok {
		return
	}
	page, err := values.Pagination()
	if err != nil {
		invalid(w, r)
		return
	}
	p, ok := workspace(w, r, values.String("workspaceId"))
	if !ok {
		return
	}
	q := nativereport.ListQuery{WorkspaceID: values.String("workspaceId"), Query: values.String("query"), State: values.String("state"), Page: page.Page, Size: page.Size}
	if !q.Valid() {
		invalid(w, r)
		return
	}
	if h.services.Works == nil {
		unavailable(w, r, "work.unavailable", "Work service is unavailable.")
		return
	}
	result, err := h.services.Works.ListWorks(r.Context(), p, q)
	if err != nil {
		workReadFailure(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, result.Works, result.Total)
}

func workReadFailure(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, nativereport.ErrForbidden) || errors.Is(err, collaborationrun.ErrForbidden) {
		fail(w, r, http.StatusForbidden, "work.forbidden", "Work access is forbidden.")
		return
	}
	fail(w, r, http.StatusInternalServerError, "work.list_failed", "The Work list could not be read.")
}
