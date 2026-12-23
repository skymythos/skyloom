package taskruntime

import (
	"context"
	"net/http"
	"strconv"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type chatProjectWorkbenchService interface {
	GetProjectWorkbench(context.Context, iam.Principal, workspaceagent.ProjectWorkbenchRequest) (api.ProjectWorkbenchSnapshot, error)
	GetProjectWorkbenchEvents(context.Context, iam.Principal, workspaceagent.ProjectWorkbenchRequest) (api.ProjectWorkbenchEvents, error)
	GetProjectWorkbenchAnalytics(context.Context, iam.Principal, workspaceagent.ProjectWorkbenchRequest) (api.ProjectAnalytics, error)
}

func (h *Handler) getChatProjectWorkbench(w http.ResponseWriter, r *http.Request) {
	h.queryChatProjectWorkbench(w, r, "snapshot")
}
func (h *Handler) getChatProjectWorkbenchEvents(w http.ResponseWriter, r *http.Request) {
	h.queryChatProjectWorkbench(w, r, "events")
}
func (h *Handler) getChatProjectWorkbenchAnalytics(w http.ResponseWriter, r *http.Request) {
	h.queryChatProjectWorkbench(w, r, "analytics")
}

func (h *Handler) queryChatProjectWorkbench(w http.ResponseWriter, r *http.Request, kind string) {
	q, ok := decodeProjectWorkbench(w, r, kind)
	if !ok {
		return
	}
	p, ok := workspace(w, r, q.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	service, ok := h.services.Chat.(chatProjectWorkbenchService)
	if !ok {
		unavailable(w, r, "chat.projects_unavailable", "项目工作台服务不可用。")
		return
	}
	var result any
	var err error
	switch kind {
	case "events":
		w.Header().Add("Vary", "X-Fusion-Workbench-View")
		result, err = service.GetProjectWorkbenchEvents(r.Context(), p, q)
	case "analytics":
		result, err = service.GetProjectWorkbenchAnalytics(r.Context(), p, q)
	default:
		result, err = service.GetProjectWorkbench(r.Context(), p, q)
	}
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, result)
}

func decodeProjectWorkbench(w http.ResponseWriter, r *http.Request, kind string) (workspaceagent.ProjectWorkbenchRequest, bool) {
	fields := []decode.Field{{Name: "workspaceId", Required: true}, {Name: "projectId", Required: true}, {Name: "parentConversationId", Required: true}}
	if kind == "events" {
		fields = append(fields, decode.Field{Name: "afterCursor"}, decode.Field{Name: "limit"})
	}
	if kind == "analytics" {
		fields = append(fields, decode.Field{Name: "from"}, decode.Field{Name: "to"})
	}
	v, ok := query(w, r, fields...)
	q := workspaceagent.ProjectWorkbenchRequest{}
	if !ok {
		return q, false
	}
	q.WorkspaceID, q.ProjectID, q.ParentConversationID = v.String("workspaceId"), v.String("projectId"), v.String("parentConversationId")
	if kind == "events" {
		view := r.Header.Get("X-Fusion-Workbench-View")
		if view != "" && view != "projection-v1" {
			invalid(w, r)
			return q, false
		}
		q.ProjectionOnly = view == "projection-v1"
	}
	var err error
	q.AfterCursor, q.Limit, err = parseWorkbenchPaging(v.String("afterCursor"), v.String("limit"))
	if err == nil {
		q.From, q.To, err = parseWorkbenchWindow(v.String("from"), v.String("to"))
	}
	if err != nil {
		invalid(w, r)
		return q, false
	}
	return q, true
}

func parseWorkbenchPaging(afterText, limitText string) (uint64, int, error) {
	var after uint64
	var limit int
	var err error
	if afterText != "" {
		after, err = strconv.ParseUint(afterText, 10, 64)
	}
	if err != nil || limitText == "" {
		return after, limit, err
	}
	limit, err = strconv.Atoi(limitText)
	if limit < 1 || limit > 200 {
		err = workspaceagent.ErrInvalid
	}
	return after, limit, err
}

func parseWorkbenchWindow(fromText, toText string) (*time.Time, *time.Time, error) {
	from, err := parseWorkbenchTime(fromText)
	if err != nil {
		return from, nil, err
	}
	to, err := parseWorkbenchTime(toText)
	if err != nil {
		return from, to, err
	}
	if from != nil && to != nil && !from.Before(*to) {
		return from, to, workspaceagent.ErrInvalid
	}
	return from, to, nil
}

func parseWorkbenchTime(value string) (*time.Time, error) {
	if value == "" {
		return nil, nil
	}
	v, err := time.Parse(time.RFC3339Nano, value)
	return &v, err
}
