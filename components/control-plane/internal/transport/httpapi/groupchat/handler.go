// Package groupchathttp 提供 IM 群记录的只读 Web 投影；浏览器不能写入群消息或提交 Runner ACK。
package groupchathttp

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"github.com/google/uuid"
)

// RoleAuthorizer 保留原启动装配合同；只读阶段不从 Web 请求调用。
type RoleAuthorizer func(context.Context, iam.Principal, string) error
type CurrentPrincipalResolver func(context.Context, string) (iam.Principal, error)
type HumanDisplayNames interface {
	ResolveDisplayNames(context.Context, []string) (map[string]string, error)
}
type EmployeeDisplayNames interface {
	ResolveDisplayNames(context.Context, []string) (map[string]employee.DisplayIdentity, error)
}
type Author struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	Role string `json:"role,omitempty"`
}
type messagePage struct {
	gc.Page
	Authors map[string]Author `json:"authors,omitempty"`
}
type Handler struct {
	sandboxWorks SandboxWorkReader
	execution    ExecutionPort
	s            *domain.Service
	roleUse      RoleAuthorizer
	principals   CurrentPrincipalResolver
	humans       HumanDisplayNames
	employees    EmployeeDisplayNames
}

// SetDisplayNames 装配身份的真实来源；授权后的消息页只查询可见历史引用的 ID。
func (h *Handler) SetDisplayNames(humans HumanDisplayNames, employees EmployeeDisplayNames) error {
	if h == nil || humans == nil || employees == nil || h.humans != nil || h.employees != nil {
		return domain.ErrInvalid
	}
	h.humans, h.employees = humans, employees
	return nil
}

// SetCurrentPrincipalResolver 由启动装配调用，SSE 逐次重验当前 IAM；未装配时禁止订阅。
func (h *Handler) SetCurrentPrincipalResolver(resolve CurrentPrincipalResolver) error {
	if h == nil || resolve == nil || h.principals != nil {
		return domain.ErrInvalid
	}
	h.principals = resolve
	return nil
}

func New(s *domain.Service, roleUse ...RoleAuthorizer) (*Handler, error) {
	if s == nil || len(roleUse) > 1 {
		return nil, domain.ErrInvalid
	}
	h := &Handler{s: s}
	if len(roleUse) > 0 {
		h.roleUse = roleUse[0]
	}
	return h, nil
}
func (*Handler) Paths() []string {
	return []string{"GET /api/v1/group-chats/sandbox", "GET /api/v1/group-chats/events", "GET /api/v1/group-chats/list", "GET /api/v1/group-chats/get", "GET /api/v1/group-chats/messages", "GET /api/v1/group-chats/context", "GET /api/v1/group-chats/message-revision", "POST /api/v1/group-chats/create", "POST /api/v1/group-chats/execute", "POST /api/v1/group-chats/send", "POST /api/v1/group-chats/revise", "POST /api/v1/group-chats/set-member"}
}
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, e := authz.Principal(r.Context())
	if e != nil {
		response.Failure(w, r, response.Fault{Status: 401, Code: "auth.unauthenticated"})
		return
	}
	var value any
	switch r.Method + " " + r.URL.Path {
	case "GET /api/v1/group-chats/sandbox":
		value, e = h.sandbox(r.Context(), p, r)
	case "GET /api/v1/group-chats/events":
		h.serveEvents(w, r)
		return
	case "GET /api/v1/group-chats/list":
		page, err := number(r, "page", 1)
		if err != nil {
			failure(w, r, err)
			return
		}
		size, err := number(r, "size", 20)
		if err != nil {
			failure(w, r, err)
			return
		}
		items, total, err := h.s.List(r.Context(), p, int(page), int(size), r.URL.Query().Get("q"))
		if err != nil {
			failure(w, r, err)
			return
		}
		response.List(w, r, 200, items, total)
		return
	case "GET /api/v1/group-chats/get":
		g, err := h.s.Get(r.Context(), p, r.URL.Query().Get("groupChatId"))
		if err == nil && r.URL.Query().Get("topicId") != "" {
			topic, topicErr := h.s.GetTopic(r.Context(), p, g.ID, r.URL.Query().Get("topicId"))
			if topicErr != nil {
				err = topicErr
			} else if topic.AudienceRevision != g.AudienceRevision {
				err = domain.ErrConflict
			} else {
				g.TopicID, g.Generation, g.CommittedSeq, g.Membership, g.ProjectionScope = topic.TopicID, topic.Generation, topic.CommittedSeq, topic.Membership, topic.ProjectionScope
				g.CanonicalGroupChatID, g.CanonicalTopicID = topic.CanonicalGroupChatID, topic.CanonicalTopicID
			}
		}
		value, e = g, err
	case "GET /api/v1/group-chats/message-revision":
		revision, err := number(r, "revision", 0)
		if err != nil {
			failure(w, r, err)
			return
		}
		q := r.URL.Query()
		value, e = h.s.MessageRevision(r.Context(), p, q.Get("groupChatId"), q.Get("topicId"), q.Get("messageId"), revision)
	case "GET /api/v1/group-chats/messages", "GET /api/v1/group-chats/context":
		var request domain.ReadRequest
		request, e = readRequest(r)
		if e != nil {
			failure(w, r, e)
			return
		}
		if r.URL.Path == "/api/v1/group-chats/messages" {
			var page gc.Page
			var ids []string
			page, ids, e = h.s.MessagesWithAuthorIDs(r.Context(), p, request)
			if e == nil {
				value, e = h.messagePage(r.Context(), page, ids)
			}
		} else {
			value, e = h.s.Context(r.Context(), p, request)
		}
	case "POST /api/v1/group-chats/create", "POST /api/v1/group-chats/execute", "POST /api/v1/group-chats/send", "POST /api/v1/group-chats/revise", "POST /api/v1/group-chats/set-member":
		// 保留已发布的路由，旧网页也明确拒绝；IM 通过领域服务同步和执行，不走这些 Web 命令。
		response.Failure(w, r, response.Fault{Status: http.StatusForbidden, Code: "groupchat.web_read_only", Info: "Web 群聊目前仅支持查看，请在 IM 群中继续交流。"})
		return
	default:
		response.Failure(w, r, response.Fault{Status: 404, Code: "http.not_found"})
		return
	}
	if e != nil {
		failure(w, r, e)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) messagePage(ctx context.Context, page gc.Page, ids []string) (messagePage, error) {
	out := messagePage{Page: page, Authors: map[string]Author{}}
	if h.humans == nil || h.employees == nil {
		return out, nil
	}
	humanIDs := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, err := uuid.Parse(id); err == nil {
			humanIDs = append(humanIDs, id)
		}
	}
	humans, err := h.humans.ResolveDisplayNames(ctx, humanIDs)
	if err != nil {
		return messagePage{}, err
	}
	employees, err := h.employees.ResolveDisplayNames(ctx, ids)
	if err != nil {
		return messagePage{}, err
	}
	for _, id := range ids {
		author := Author{ID: id, Kind: "unknown"}
		if name, ok := humans[id]; ok {
			name = strings.TrimSpace(name)
			if name != "" && name != id {
				author.Name, author.Kind = name, "human"
			}
		}
		if person, ok := employees[id]; ok {
			name := strings.TrimSpace(person.Name)
			if name != "" && name != id {
				author.Name, author.Kind, author.Role = name, "agent", string(person.Kind)
			}
		}
		out.Authors[id] = author
	}
	return out, nil
}
func number(r *http.Request, key string, fallback int64) (int64, error) {
	value := r.URL.Query().Get(key)
	if value == "" {
		return fallback, nil
	}
	n, e := strconv.ParseInt(value, 10, 64)
	if e != nil || n < 0 {
		return 0, domain.ErrInvalid
	}
	return n, nil
}
func readRequest(r *http.Request) (domain.ReadRequest, error) {
	q := r.URL.Query()
	out := domain.ReadRequest{GroupChatID: q.Get("groupChatId"), TopicID: q.Get("topicId"), Generation: q.Get("generation")}
	var e error
	out.AfterSeq, e = number(r, "afterSeq", 0)
	if e != nil {
		return out, e
	}
	limit, e := number(r, "limit", 100)
	if e != nil {
		return out, e
	}
	out.Limit = int(limit)
	if q.Has("cutoffSeq") {
		n, err := number(r, "cutoffSeq", 0)
		if err != nil {
			return out, err
		}
		out.CutoffSeq = &n
	}
	return out, nil
}
func failure(w http.ResponseWriter, r *http.Request, e error) {
	code, status := "groupchat.unavailable", 503
	switch {
	case errors.Is(e, domain.ErrInvalid):
		code, status = "groupchat.invalid", 400
	case errors.Is(e, domain.ErrForbidden):
		code, status = "groupchat.forbidden", 403
	case errors.Is(e, domain.ErrNotFound):
		code, status = "groupchat.not_found", 404
	case errors.Is(e, domain.ErrConflict):
		code, status = "groupchat.conflict", 409
	case errors.Is(e, domain.ErrWaitingContext):
		code, status = "groupchat.waiting_context", 409
	}
	response.Failure(w, r, response.Fault{Status: status, Code: code})
}
