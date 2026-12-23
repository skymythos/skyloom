package learning

import (
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	"net/http"
	"strconv"
)

func (h *Handler) recalls(w http.ResponseWriter, r *http.Request, p iam.Principal) {
	if h.Recalls == nil {
		failure(w, r, employee.ErrUnavailable)
		return
	}
	q, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}, {Name: "employeeId", Required: true}, {Name: "cursor"}, {Name: "size"}}})
	if err != nil {
		failure(w, r, employee.ErrInvalid)
		return
	}
	size := 10
	if q.String("size") != "" {
		size, err = strconv.Atoi(q.String("size"))
		if err != nil || size < 1 || size > 20 {
			failure(w, r, employee.ErrInvalid)
			return
		}
	}
	value, err := h.Recalls.Recalls(r.Context(), p, domain.RecallQuery{WorkspaceID: q.String("workspaceId"), EmployeeID: q.String("employeeId"), Cursor: q.String("cursor"), Size: size})
	if err != nil {
		failure(w, r, err)
		return
	}
	response.OK(w, r, value)
}
