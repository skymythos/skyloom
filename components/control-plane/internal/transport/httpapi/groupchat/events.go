package groupchathttp

import (
	"context"
	"net/http"
	"strconv"
	"time"

	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/sse"
)

type groupEventReader interface {
	GetTopic(context.Context, iam.Principal, string, string) (domain.Group, error)
}

// serveEvents 推送受权水位提示，正文仍从 messages API 补齐。提示允许合并和重发。
// 服务端逐秒读取共享 PG 水位，跨进程同样有效；每次读取重验当前 IAM/群授权。
func (h *Handler) serveEvents(w http.ResponseWriter, r *http.Request) {
	p, err := authz.Principal(r.Context())
	if err != nil {
		failure(w, r, domain.ErrForbidden)
		return
	}
	q := r.URL.Query()
	if q.Get("groupChatId") == "" || q.Get("topicId") == "" {
		failure(w, r, domain.ErrInvalid)
		return
	}
	if h.principals == nil {
		failure(w, r, domain.ErrForbidden)
		return
	}
	user := p.SubjectID
	p, err = h.principals(r.Context(), user)
	if err != nil || p.SubjectID != user || p.Status != iam.UserActive || p.IsService() {
		failure(w, r, domain.ErrForbidden)
		return
	}
	g, err := h.s.GetTopic(r.Context(), p, q.Get("groupChatId"), q.Get("topicId"))
	if err != nil {
		failure(w, r, err)
		return
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	// 周期性结束连接，使重连重新经过 session-cookie 验真；正文日志不会丢失。
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	streamGroupChanges(ctx, sse.Begin(w), h.s, h.principals, p.SubjectID, g, ticker.C)
}

type groupWatermark struct {
	GroupChatID      string `json:"groupChatId"`
	TopicID          string `json:"topicId"`
	Generation       string `json:"generation"`
	CommittedSeq     int64  `json:"committedSeq"`
	AudienceRevision int64  `json:"audienceRevision"`
	ProjectionScope  string `json:"projectionScope"`
}

func groupProjection(g domain.Group) groupWatermark {
	return groupWatermark{g.ID, g.TopicID, g.Generation, g.CommittedSeq, g.AudienceRevision, g.ProjectionScope}
}

func streamGroupChanges(ctx context.Context, stream *sse.Writer, reader groupEventReader, principals CurrentPrincipalResolver, user string, initial domain.Group, ticks <-chan time.Time) {
	current := groupProjection(initial)
	var revision uint64 = 1
	if stream.Event(sse.Event{ID: "1", Type: "group.context.available", Data: current}) != nil {
		return
	}
	quiet := 0
	for {
		select {
		case <-ctx.Done():
			return
		case _, open := <-ticks:
			if !open {
				return
			}
			p, err := principals(ctx, user)
			if err != nil || p.SubjectID != user || p.Status != iam.UserActive || p.IsService() {
				_ = stream.Event(sse.Event{ID: strconv.FormatUint(revision+1, 10), Type: "group.access.revoked", Data: map[string]string{"code": "groupchat.forbidden"}})
				return
			}
			g, err := reader.GetTopic(ctx, p, initial.ID, initial.TopicID)
			if err != nil {
				// 读取失败时不能继续确认旧授权。提示失效，客户端删除缓存后重连。
				_ = stream.Event(sse.Event{ID: strconv.FormatUint(revision+1, 10), Type: "group.access.revoked", Data: map[string]string{"code": "groupchat.unavailable"}})
				return
			}
			next := groupProjection(g)
			if next != current {
				current = next
				revision++
				if stream.Event(sse.Event{ID: strconv.FormatUint(revision, 10), Type: "group.context.available", Data: current}) != nil {
					return
				}
				quiet = 0
			} else {
				quiet++
				if quiet == 20 {
					if stream.Heartbeat() != nil {
						return
					}
					quiet = 0
				}
			}
		}
	}
}
