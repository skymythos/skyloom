package learning

import (
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"net/http"
	"strconv"
)

func (h *Handler) catalog(r *http.Request, p iam.Principal) (any, error) {
	q, err := decode.Query(r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}, {Name: "employeeId"}, {Name: "page"}, {Name: "size"}}})
	if err != nil {
		return nil, employee.ErrInvalid
	}
	page, size := 1, 20
	if q.String("page") != "" {
		page, err = strconv.Atoi(q.String("page"))
		if err != nil {
			return nil, employee.ErrInvalid
		}
	}
	if q.String("size") != "" {
		size, err = strconv.Atoi(q.String("size"))
		if err != nil {
			return nil, employee.ErrInvalid
		}
	}
	if page < 1 || size < 1 || size > 50 {
		return nil, employee.ErrInvalid
	}
	if r.URL.Path == "/api/v1/learning/sources" {
		return h.Service.FormationSources(r.Context(), p, q.String("workspaceId"), page, size)
	}
	return h.Service.Formations(r.Context(), p, q.String("employeeId"), q.String("workspaceId"), page, size)
}
func publicFormationPage(page domain.FormationPage) any {
	items := make([]formationView, 0, len(page.Items))
	for _, f := range page.Items {
		items = append(items, formationView{Formation: f})
	}
	return struct {
		Items []formationView `json:"items"`
		Page  int             `json:"page"`
		Size  int             `json:"size"`
		Total int             `json:"total"`
	}{items, page.Page, page.Size, page.Total}
}
