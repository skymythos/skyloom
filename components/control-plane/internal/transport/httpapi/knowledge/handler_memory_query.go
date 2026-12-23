package knowledgehttp

import (
	"net/http"
	"strconv"

	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/memoryquery"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h *Handler) memoryList(w http.ResponseWriter, r *http.Request) {
	if !h.memoryAvailable(w, r) {
		return
	}
	principal, err := authz.Principal(r.Context())
	if err != nil {
		response.Failure(w, r, response.Fault{Status: http.StatusUnauthorized, Code: "auth.unauthorized", Info: "Authentication required."})
		return
	}
	query, values, err := memoryquery.Decode(r, decode.Field{Name: "category"})
	if err != nil {
		h.memoryFailure(w, r, personalmemory.ErrInvalid)
		return
	}
	value, err := h.memory().PageMemories(r.Context(), principal, personalmemory.MemoryQuery{PageQuery: query, Category: values.String("category")})
	h.memoryResult(w, r, value, err)
}

func (h *Handler) memoryGet(w http.ResponseWriter, r *http.Request) {
	if !h.memoryAvailable(w, r) {
		return
	}
	values, principal, ok := h.iamQuery(w, r, decode.Spec{Fields: []decode.Field{{Name: "memoryId", Required: true}}})
	if !ok {
		return
	}
	value, err := h.memory().GetMemory(r.Context(), principal, values.String("memoryId"))
	h.memoryResult(w, r, value, err)
}

func (h *Handler) memoryHistory(w http.ResponseWriter, r *http.Request) {
	if !h.memoryAvailable(w, r) {
		return
	}
	values, principal, ok := h.iamQuery(w, r, decode.Spec{Fields: []decode.Field{{Name: "memoryId", Required: true}, {Name: "cursor"}, {Name: "size"}}})
	if !ok {
		return
	}
	size := 20
	if raw := values.String("size"); raw != "" {
		var err error
		size, err = strconv.Atoi(raw)
		if err != nil || size < 1 {
			h.memoryFailure(w, r, personalmemory.ErrInvalid)
			return
		}
	}
	value, err := h.memory().HistoryPage(r.Context(), principal, values.String("memoryId"), values.String("cursor"), size)
	h.memoryResult(w, r, value, err)
}

func (h *Handler) memoryResult(w http.ResponseWriter, r *http.Request, value any, err error) {
	if err != nil {
		h.memoryFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}
