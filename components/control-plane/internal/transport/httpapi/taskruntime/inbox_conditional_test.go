package taskruntime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/taskqueue"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type conditionalInboxProbe struct {
	ChatService
	queueReaderFixture
	native workspaceagent.NativeInboxPage
	queue  taskqueue.Page
}

func (s *conditionalInboxProbe) ListInbox(context.Context, identity.Principal, string, api.InboxQuery) (workspaceagent.NativeInboxPage, error) {
	return s.native, nil
}

func (s *conditionalInboxProbe) ListTaskQueue(context.Context, identity.Principal, taskqueue.Query) (taskqueue.Page, error) {
	return s.queue, nil
}

func TestInboxConditionalPagesRequireSameScopeAndContents(t *testing.T) {
	probe := &conditionalInboxProbe{
		native: workspaceagent.NativeInboxPage{Items: []api.InboxItem{{ID: "a"}}, Sources: []workspaceagent.InboxSourceStatus{{Source: "skybot", Status: "ready"}}, SnapshotVersion: "one"},
		queue:  taskqueue.Page{Items: []taskqueue.Item{{ID: "a"}}, Total: 42, SnapshotVersion: "one"},
	}
	handler := New(Services{Chat: probe, Queue: probe})
	read := func(path, tag, machine string) *httptest.ResponseRecorder {
		t.Helper()
		r := authenticatedRequest(http.MethodGet, path, nil)
		r.Header.Set("If-None-Match", tag)
		r.Header.Set("X-Fusion-Inbox-View", "summary-v1")
		r.Header.Set("X-Fusion-Machine-ID", machine)
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, r)
		return out
	}
	const native = "/api/v1/chat/inbox-list?workspaceId=w&source=skybot&limit=20"
	const queue = "/api/v1/task/queue-list?workspaceId=w&status=paused&size=20&page=2"
	for _, path := range []string{native, queue} {
		first := read(path, "", "")
		tag := first.Header().Get("ETag")
		if first.Code != 200 || !strings.HasPrefix(tag, `W/"inbox-v1-`) {
			t.Fatalf("%s first: %+v", path, first)
		}
		if path == native {
			probe.native.AsOf = time.Now()
			probe.native.SnapshotVersion = "two"
		} else {
			probe.queue.SnapshotVersion = "two"
		}
		second := read(path, tag, "")
		if second.Code != 304 || second.Body.Len() != 0 || second.Header().Get("ETag") != tag || second.Header().Get("X-Fusion-Inbox-Revision") == first.Header().Get("X-Fusion-Inbox-Revision") {
			t.Fatalf("page or revision lost: %+v", second)
		}
		if path == native {
			if read(path, tag, "machine-a").Code != 200 || read(path+"&kind=question", tag, "").Code != 200 {
				t.Fatal("scope mismatch accepted")
			}
			probe.native.Items[0].Title = "新标题"
			if read(path, tag, "").Code != 200 {
				t.Fatal("changed title reused")
			}
			probe.native.Sources[0].Status = "unavailable"
			if out := read(path, tag, ""); out.Header().Get("ETag") != "" || out.Header().Get("X-Fusion-Inbox-Revision") != "" {
				t.Fatal("unavailable scope reused")
			}
		} else {
			if read(strings.Replace(path, "page=2", "page=3", 1), tag, "").Code != 200 {
				t.Fatal("wrong offset reused")
			}
			probe.queue.Total++
			if read(path, tag, "").Code != 200 {
				t.Fatal("changed total reused")
			}
			probe.queue.SnapshotVersion = ""
			if out := read(path, tag, ""); out.Header().Get("ETag") != "" || out.Code != 200 {
				t.Fatal("unversioned page reused")
			}
		}
	}
}
