package taskruntime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func testOfficialModelBrowser(owner string) func(context.Context, *http.Request) (iam.Principal, bool) {
	return func(_ context.Context, _ *http.Request) (iam.Principal, bool) {
		return iam.Principal{SubjectID: owner, WorkspaceIDs: []string{"w"}}, owner != ""
	}
}

func TestOfficialModelEndpointsRequireSameActorBrowserSession(t *testing.T) {
	for _, endpoint := range []struct {
		url, input string
		ok         int
	}{
		{"/api/v1/chat/send", `{"workspaceId":"w","text":"hello","modelRef":{"gatewayId":"personal-openai","model":"gpt-5.4"}}`, http.StatusAccepted},
		{"/api/v1/chat/main-input-send", `{"workspaceId":"w","conversationId":"main","text":"hello","modelRef":{"gatewayId":"personal-openai","model":"gpt-5.4"}}`, http.StatusAccepted},
		{"/api/v1/chat/configuration", `{"workspaceId":"w","snapshot":true,"purpose":"personal_skybot"}`, http.StatusOK},
		{"/api/v1/task/create", `{"workspaceId":"w","title":"test","modelRef":{"gatewayId":"personal-openai","model":"gpt-5.4"}}`, http.StatusAccepted},
	} {
		t.Run(endpoint.url, func(t *testing.T) {
			for _, browser := range []string{"", "another-user", "user-1"} {
				t.Run("browser="+browser, func(t *testing.T) {
					chat := &mainInputHTTPStub{}
					tasks := &officialTaskFixture{fakeTasks: &fakeTasks{}}
					var service ChatService = chat
					if endpoint.ok == http.StatusOK {
						service = snapshotPersonalProviderChat{newSnapshotChat()}
					}
					h := New(Services{Chat: service, Tasks: taskcontract.Application{Tasks: tasks}, BrowserSession: testOfficialModelBrowser(browser)})
					request := authenticatedRequest(http.MethodPost, endpoint.url, []byte(endpoint.input))
					request.Header.Set("Idempotency-Key", "official-model-key")
					w := httptest.NewRecorder()
					h.ServeHTTP(w, request)
					want := endpoint.ok
					if browser != "user-1" {
						want = http.StatusForbidden
						if chat.submitRequest.IdempotencyKey != "" || chat.inputCalls != 0 || tasks.userID != "" {
							t.Fatal("delegated actor reached an official-model execution port")
						}
					}
					if w.Code != want {
						t.Fatalf("status=%d want=%d, body=%s", w.Code, want, w.Body)
					}
				})
			}
		})
	}
}

func TestManagedChatModelDoesNotRequireBrowserSession(t *testing.T) {
	chat := &mainInputHTTPStub{}
	h := New(Services{Chat: chat})
	req := authenticatedRequest(http.MethodPost, "/api/v1/chat/send", []byte(`{"workspaceId":"w","text":"hello","modelRef":{"gatewayId":"managed","model":"model"}}`))
	req.Header.Set("Idempotency-Key", "managed")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusAccepted || chat.submitRequest.ModelRef == nil || chat.submitRequest.ModelRef.GatewayID != "managed" {
		t.Fatalf("managed bridge request changed: %d, %s", w.Code, w.Body)
	}
}
