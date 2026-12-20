package taskruntime

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/taskqueue"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

// TaskQueueReader 提供当前用户授权范围内的统一任务列表，不改变两侧执行模型。
type TaskQueueReader interface {
	ListTaskFollowups(context.Context, identity.Principal, taskqueue.FollowupQuery) ([]taskqueue.FollowupStatus, error)
	ListTaskQueue(context.Context, identity.Principal, taskqueue.Query) (taskqueue.Page, error)
}

func (h *Handler) listTaskQueue(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "page"}, decode.Field{Name: "size"}, decode.Field{Name: "query"}, decode.Field{Name: "status"})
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
	q := taskqueue.Query{WorkspaceID: values.String("workspaceId"), Query: values.String("query"), Status: values.String("status"), Page: page.Page, Size: page.Size}
	q.Summary = r.Header.Get("X-Fusion-Inbox-View") == "summary-v1" && q.Status == "paused" && q.Query == ""
	if q.Summary && q.Page == 1 {
		tag := r.Header.Get("If-None-Match")
		rev, ok := strings.CutPrefix(tag, `W/"`)
		if ok {
			if value, found := strings.CutSuffix(rev, fmt.Sprintf(`-%d"`, q.Size)); found {
				q.KnownRevision = value
			}
		}
	}
	if !q.Valid() {
		invalid(w, r)
		return
	}
	if h.services.Queue == nil {
		unavailable(w, r, "task.queue_unavailable", "The task queue is unavailable.")
		return
	}
	result, err := h.services.Queue.ListTaskQueue(r.Context(), p, q)
	if err != nil {
		if errors.Is(err, collaborationrun.ErrForbidden) {
			fail(w, r, http.StatusForbidden, "task.queue_forbidden", "Task queue access is forbidden.")
			return
		}
		fail(w, r, http.StatusInternalServerError, "task.queue_failed", "The task queue could not be read.")
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Add("Vary", "X-Fusion-Inbox-View")
	if q.Summary && result.SnapshotVersion != "" {
		w.Header().Set("X-Fusion-Inbox-Revision", result.SnapshotVersion)
		if q.Page == 1 {
			w.Header().Set("ETag", fmt.Sprintf(`W/"%s-%d"`, result.SnapshotVersion, q.Size))
			if result.NotModified && result.SnapshotVersion == q.KnownRevision {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		} else if response.InboxNotModified(w, r, response.InboxDigest("task-questions-v1", p.SubjectID, q.WorkspaceID, q.Status, q.Page, q.Size, result.Total, result.Items)) {
			return
		}
	}
	response.List(w, r, http.StatusOK, result.Items, result.Total)
}

func (h *Handler) listTaskFollowups(w http.ResponseWriter, r *http.Request) {
	var input taskqueue.FollowupQuery
	if !body(w, r, &input) {
		return
	}
	if !input.Valid() || r.URL.RawQuery != "" {
		invalid(w, r)
		return
	}
	p, ok := workspace(w, r, input.WorkspaceID)
	if !ok {
		return
	}
	if h.services.Queue == nil {
		unavailable(w, r, "task.queue_unavailable", "The task queue is unavailable.")
		return
	}
	items, err := h.services.Queue.ListTaskFollowups(r.Context(), p, input)
	if errors.Is(err, collaborationrun.ErrForbidden) {
		fail(w, r, http.StatusForbidden, "task.queue_forbidden", "Task queue access is forbidden.")
		return
	}
	if err != nil || len(items) != len(input.Items) {
		fail(w, r, http.StatusInternalServerError, "task.followups_failed", "Task follow-ups could not be read.")
		return
	}
	response.OK(w, r, struct {
		WorkspaceID string                     `json:"workspaceId"`
		UserID      string                     `json:"userId"`
		Items       []taskqueue.FollowupStatus `json:"items"`
	}{WorkspaceID: input.WorkspaceID, UserID: p.SubjectID, Items: items})
}
