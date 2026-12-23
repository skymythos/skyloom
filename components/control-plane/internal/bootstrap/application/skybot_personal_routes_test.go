package application

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

const skyBotPersonalStatusPath = "/api/v1/skybot/personal-runner/status"

func TestSkyBotPersonalStatusWithoutLegacyFlag(t *testing.T) {
	t.Setenv("FUSION_SKYBOT_PERSONAL_RUNNER_ENABLED", "")
	stack := assembleSmokeStack(t)
	handler := stack.h.servers.console.Handler

	anonymous := httptest.NewRecorder()
	handler.ServeHTTP(anonymous, httptest.NewRequest(http.MethodGet, skyBotPersonalStatusPath, nil))
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous personal Runner status = %d, want 401: %s", anonymous.Code, anonymous.Body)
	}

	session := skyBotPersonalAdminSession(t, stack)
	requireSkyBotPersonalStatus(t, handler, session, false)

	request := httptest.NewRequest(http.MethodPost, "/api/v1/skybot-personal-runner-settings/save", strings.NewReader(`{"enabled":true,"expectedRevision":0}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", "enable-personal-runner")
	request.AddCookie(session)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("enable personal Runner = %d, want 200: %s", response.Code, response.Body)
	}

	requireSkyBotPersonalStatus(t, handler, session, true)
}

func TestSkyBotPersonalRunnerRetiredWithLegacyFlagEnabled(t *testing.T) {
	t.Setenv("FUSION_SKYBOT_PERSONAL_RUNNER_ENABLED", "true")
	stack := assembleSmokeStack(t)
	handler := stack.h.servers.console.Handler
	session := skyBotPersonalAdminSession(t, stack)
	requireSkyBotPersonalStatus(t, handler, session, true)

	service := stack.rt.foundation.identity.service
	identityRequest := httptest.NewRequest(http.MethodGet, skyBotPersonalStatusPath, nil)
	identityRequest.AddCookie(session)
	principal, ok := identity.NewSessionAuthenticator(service).AuthenticateRequest(t.Context(), identityRequest)
	if !ok {
		t.Fatal("could not resolve the signed-in browser principal")
	}
	workspaces, err := service.ListWorkspaces(t.Context(), principal)
	if err != nil || len(workspaces) != 1 {
		t.Fatalf("resolve the browser owner's workspace: %+v, %v", workspaces, err)
	}
	inference := `{"workspaceId":"` + workspaces[0].ID + `","runtime":"pi","model":"test-personal-model","prompt":"test prompt"}`

	for _, tc := range []struct {
		path, body string
		browser    bool
		want       int
	}{
		{"pair", `{}`, true, http.StatusGone},
		{"device/pair", `{"code":"unused-code"}`, false, http.StatusGone},
		{"connect", `{}`, true, http.StatusGone},
		{"refresh", `{}`, true, http.StatusGone},
		{"chat/run", inference, true, http.StatusGone},
		{"task/run", inference, true, http.StatusGone},
		{"unpair", `{}`, true, http.StatusOK},
	} {
		t.Run(tc.path, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/api/v1/skybot/personal-runner/"+tc.path, strings.NewReader(tc.body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Idempotency-Key", "retired-"+tc.path)
			if tc.browser {
				request.AddCookie(session)
			}
			result := httptest.NewRecorder()
			handler.ServeHTTP(result, request)
			if result.Code != tc.want {
				t.Fatalf("personal Runner %s = %d, want %d: %s", tc.path, result.Code, tc.want, result.Body)
			}
		})
	}
}

func skyBotPersonalAdminSession(t *testing.T, stack *smokeStack) *http.Cookie {
	t.Helper()
	const email, password = "runner-admin@fusion-local.test", "runner-admin-test-password"
	_, err := stack.rt.foundation.identity.service.Bootstrap(t.Context(), identity.BootstrapInput{
		Email: email, DisplayName: "Runner Admin", Password: password,
		OrganizationName: "Runner Test", OrganizationSlug: "runner-test",
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(`{"email":"`+email+`","password":"`+password+`"}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	stack.h.servers.console.Handler.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent {
		t.Fatalf("log in personal Runner test user = %d, want 204: %s", response.Code, response.Body)
	}
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == "fusion_session" && cookie.Value != "" {
			return cookie
		}
	}
	t.Fatal("login did not issue a browser session")
	return nil
}

func requireSkyBotPersonalStatus(t *testing.T, handler http.Handler, session *http.Cookie, enabled bool) {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, skyBotPersonalStatusPath, nil)
	request.AddCookie(session)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.HasPrefix(response.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("personal Runner status = %d %s, want 200 JSON: %s", response.Code, response.Header().Get("Content-Type"), response.Body)
	}
	var status struct {
		Code string `json:"code"`
		Data struct {
			Enabled *bool             `json:"enabled"`
			Models  []json.RawMessage `json:"models"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.Code != "ok" || status.Data.Enabled == nil || *status.Data.Enabled != enabled || status.Data.Models == nil {
		t.Fatalf("personal Runner status = %s, want enabled=%t and a model list", response.Body, enabled)
	}
}
