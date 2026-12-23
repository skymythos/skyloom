package taskruntime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type inboxChatProbe struct {
	ChatService
	q               api.InboxQuery
	user, workspace string
	calls           int
	err             error
}

func (p *inboxChatProbe) ListInbox(_ context.Context, actor iam.Principal, workspace string, q api.InboxQuery) (workspaceagent.NativeInboxPage, error) {
	p.q, p.user, p.workspace = q, actor.SubjectID, workspace
	p.calls++
	return workspaceagent.NativeInboxPage{Items: []api.InboxItem{}, Coverage: "partial", Sources: []workspaceagent.InboxSourceStatus{}, MissingItemIDs: []string{}}, p.err
}

func TestChatInboxHTTPValidatesBoundedQueryAndOwner(t *testing.T) {
	probe := &inboxChatProbe{}
	handler := New(Services{Chat: probe})
	for _, query := range []string{"limit=0", "limit=101", "limit=invalid", "source=other", "kind=unknown", "cursor=invalid", "itemIds=one,,two"} {
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, authenticatedRequest(http.MethodGet, "/api/v1/chat/inbox-list?workspaceId=w&"+query, nil))
		if out.Code != 400 {
			t.Fatalf("%s: %d %s", query, out.Code, out.Body.String())
		}
	}
	if probe.calls != 0 {
		t.Fatal("invalid queries reached repository")
	}
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, authenticatedRequest(http.MethodGet, "/api/v1/chat/inbox-list?workspaceId=w&limit=7&source=skybot&kind=authorization", nil))
	if out.Code != 200 || probe.q.Limit != 7 || probe.q.Source != "skybot" || probe.q.Kind != "authorization" || probe.user != "user-1" || probe.workspace != "w" {
		t.Fatalf("query scope: %+v %d %s", probe, out.Code, out.Body.String())
	}
}

func TestChatInboxHTTPRejectsMissingScopeAndUnavailableCapability(t *testing.T) {
	probe := &inboxChatProbe{}
	handler := New(Services{Chat: probe})
	for _, path := range []string{"/api/v1/chat/inbox-list", "/api/v1/chat/inbox-list?workspaceId=foreign"} {
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, authenticatedRequest(http.MethodGet, path, nil))
		if out.Code < 400 || probe.calls != 0 {
			t.Fatalf("scope reached native source %d %s", out.Code, out.Body.String())
		}
	}
	probe.err = workspaceagent.ErrForbidden
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, authenticatedRequest(http.MethodGet, "/api/v1/chat/inbox-list?workspaceId=w", nil))
	if out.Code != 403 {
		t.Fatalf("source denial lost %d %s", out.Code, out.Body.String())
	}
	without := New(Services{Chat: &questionChatStub{}})
	out = httptest.NewRecorder()
	without.ServeHTTP(out, authenticatedRequest(http.MethodGet, "/api/v1/chat/inbox-list?workspaceId=w", nil))
	if out.Code != 503 {
		t.Fatalf("missing capability became empty %d %s", out.Code, out.Body.String())
	}
}
