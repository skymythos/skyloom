package agentshttp

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestEventAPIEnforcesWorkspaceBeforeQueueAccess(t *testing.T) {
	for _, path := range []string{"event-list", "subscription-list", "delivery-list", "event-get"} {
		r := httptest.NewRequest("GET", "/api/v1/cowork-events/"+path+"?workspaceId=other", nil)
		r = r.WithContext(iam.WithPrincipal(r.Context(), iam.Principal{SubjectID: "u", WorkspaceIDs: []string{"w"}}))
		w := httptest.NewRecorder()
		EventsHandler{}.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal(path, w.Code)
		}
	}
	r := httptest.NewRequest("POST", "/api/v1/cowork-events/request-run", strings.NewReader(`{"workspaceId":"w","unknown":true}`))
	w := httptest.NewRecorder()
	EventsHandler{}.ServeHTTP(w, r)
	if w.Code != 400 {
		t.Fatal(w.Code)
	}
}

// 已退役的助手字段 agentCoworkId 不再是请求合同的一部分。严格解码返回 400，调用方不会误以为它仍然生效。
func TestRequestRunRejectsTheRetiredAssistantField(t *testing.T) {
	h := EventsHandler{Queue: &agentsservice.EventQueue{}}
	r := httptest.NewRequest("POST", "/api/v1/cowork-events/request-run", strings.NewReader(`{"workspaceId":"w","definitionId":"d","revision":1,"inputs":{},"agentCoworkId":"acw-1"}`))
	r.Header.Set("Idempotency-Key", "key")
	r = r.WithContext(iam.WithPrincipal(r.Context(), workspaceAdmin()))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 400 {
		t.Fatal(w.Code, w.Body.String())
	}
}

// 触发器不再携带 environmentId。严格解码对这个旧字段返回 400，调用方不会误以为它仍然生效。
func TestTriggerRequestsRejectTheLegacyEnvironmentField(t *testing.T) {
	queue := EventsHandler{Queue: &agentsservice.EventQueue{}}
	runs := Handler{Service: &agentsservice.Service{}}
	for path, handler := range map[string]http.Handler{
		"/api/v1/cowork/run-create":               runs,
		"/api/v1/cowork-events/request-run":       queue,
		"/api/v1/cowork-events/subscription-save": queue,
	} {
		t.Run(path, func(t *testing.T) {
			body := `{"workspaceId":"w","definitionId":"d","revision":1,"inputs":{},"environmentId":"env-a"}`
			if strings.HasSuffix(path, "subscription-save") {
				body = `{"workspaceId":"w","subscription":{"id":"s","workspaceId":"w","source":"x","type":"y","definitionId":"d","revision":1,"environmentId":"env-a"}}`
			}
			r := httptest.NewRequest("POST", path, strings.NewReader(body))
			r.Header.Set("Idempotency-Key", "key")
			r = r.WithContext(iam.WithPrincipal(r.Context(), workspaceAdmin()))
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != 400 {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
}

// request-run 把请求交给队列；没有 Idempotency-Key 时队列拒绝它。
func TestRequestRunPassesTheRequestToTheQueue(t *testing.T) {
	h := EventsHandler{Queue: &agentsservice.EventQueue{}}
	r := httptest.NewRequest("POST", "/api/v1/cowork-events/request-run", strings.NewReader(`{"workspaceId":"w","definitionId":"d","revision":1,"inputs":{}}`))
	r = r.WithContext(iam.WithPrincipal(r.Context(), workspaceMember()))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "cowork.invalid") {
		t.Fatal(w.Code, w.Body.String())
	}
}
