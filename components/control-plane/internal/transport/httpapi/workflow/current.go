package workflow

import (
	"context"
	"net/http"

	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h *Handler) deleteFlow(w http.ResponseWriter, r *http.Request) {
	var request flowregistry.DeleteRequest
	if !h.body(w, r, &request) || !h.manage(w, r, request.WorkspaceID) {
		return
	}
	h.deleteResource(w, r, h.services.Flows != nil, func(ctx context.Context) error {
		return h.services.Flows.Delete(ctx, request)
	}, h.flowFailure)
}

func (h *Handler) deleteResource(w http.ResponseWriter, r *http.Request, ready bool, remove func(context.Context) error, failure func(http.ResponseWriter, *http.Request, error)) {
	if !ready {
		h.unavailable(w, r)
		return
	}
	if err := remove(r.Context()); err != nil {
		failure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"deleted": true})
}
