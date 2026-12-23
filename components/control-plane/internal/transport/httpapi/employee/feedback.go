package employee

import (
	"context"
	"net/http"

	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// feedbackDirectory 保持反馈与员工目录同一授权边界；HTTP 只解码和返回固定错误码。
type feedbackDirectory interface {
	SubmitFeedback(context.Context, iam.Principal, string, domain.FeedbackSubmitRequest) (domain.Feedback, error)
	FeedbackList(context.Context, iam.Principal, domain.FeedbackQuery) (domain.FeedbackPage, error)
}

func (h *Handler) feedbackSubmit(w http.ResponseWriter, r *http.Request, p iam.Principal, key string) {
	service, ok := h.config.Service.(feedbackDirectory)
	if !ok {
		h.failure(w, r, domain.ErrUnavailable)
		return
	}
	var input domain.FeedbackSubmitRequest
	if !h.body(w, r, &input) {
		return
	}
	v, err := service.SubmitFeedback(r.Context(), p, key, input)
	h.write(w, r, v, err)
}

func (h *Handler) feedbackList(w http.ResponseWriter, r *http.Request, p iam.Principal) {
	service, ok := h.config.Service.(feedbackDirectory)
	if !ok {
		h.failure(w, r, domain.ErrUnavailable)
		return
	}
	q, err := decode.Query(r, decode.Spec{Fields: []decode.Field{
		{Name: "employeeId", Required: true}, {Name: "workspaceId"}, {Name: "projectId"}, {Name: "audienceKind"}, {Name: "audienceId"}, {Name: "page"}, {Name: "size"},
	}})
	if err != nil {
		h.failure(w, r, domain.ErrInvalid)
		return
	}
	page, err := q.Pagination()
	if err != nil {
		h.failure(w, r, domain.ErrInvalid)
		return
	}
	scope := domain.ExecutionScope{WorkspaceID: q.String("workspaceId"), ProjectID: q.String("projectId"), AudienceKind: q.String("audienceKind"), AudienceID: q.String("audienceId")}
	v, err := service.FeedbackList(r.Context(), p, domain.FeedbackQuery{EmployeeID: q.String("employeeId"), ExecutionScope: scope, Page: page.Page, Size: page.Size})
	if err != nil {
		h.failure(w, r, err)
		return
	}
	response.List(w, r, 200, v.Items, v.Total)
}
