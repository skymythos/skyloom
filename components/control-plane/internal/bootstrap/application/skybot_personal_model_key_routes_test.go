package application

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestSkyBotPersonalModelKeysConsoleRoutes(t *testing.T) {
	const prefix = "/api/v1/skybot/personal-model-keys/"
	const origin = "https://fusion.example.test"
	const secret = "synthetic-official-api-key"
	const setBody = `{"gatewayId":"personal-openai","apiKey":"` + secret + `","expectedRevision":0}`
	stack := assembleSmokeStack(t)
	handler := stack.h.servers.console.Handler
	session := skyBotPersonalAdminSession(t, stack)

	type testRequest struct {
		method, path, origin, idem, body string
		session                          bool
	}
	call := func(input testRequest, want int) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(input.method, origin+input.path, strings.NewReader(input.body))
		if input.session {
			request.AddCookie(session)
		}
		if input.origin != "" {
			request.Header.Set("Origin", input.origin)
		}
		if input.idem != "" {
			request.Header.Set("Idempotency-Key", input.idem)
		}
		if input.body != "" {
			request.Header.Set("Content-Type", "application/json")
		}
		result := httptest.NewRecorder()
		handler.ServeHTTP(result, request)
		if result.Code != want || strings.Contains(result.Body.String(), secret) {
			t.Fatalf("%s %s: status=%d, want %d, redacted=%t", input.method, input.path, result.Code, want, !strings.Contains(result.Body.String(), secret))
		}
		return result
	}
	call(testRequest{method: http.MethodGet, path: prefix + "status"}, http.StatusUnauthorized)
	call(testRequest{method: http.MethodPost, path: prefix + "set", origin: origin, idem: "anonymous", body: setBody}, http.StatusUnauthorized)
	call(testRequest{method: http.MethodPost, path: prefix + "set", origin: "https://other.example.test", idem: "set-key", body: setBody, session: true}, http.StatusForbidden)
	call(testRequest{method: http.MethodPost, path: prefix + "set", idem: "set-key", body: setBody, session: true}, http.StatusForbidden)
	call(testRequest{method: http.MethodPost, path: prefix + "set", origin: origin, body: setBody, session: true}, http.StatusBadRequest)
	call(testRequest{method: http.MethodPost, path: prefix + "set", origin: origin, idem: "missing-revision", body: `{"gatewayId":"personal-openai","apiKey":"example"}`, session: true}, http.StatusBadRequest)
	call(testRequest{method: http.MethodPost, path: prefix + "set", origin: origin, idem: "non-official", body: `{"gatewayId":"apigo","apiKey":"example","expectedRevision":0}`, session: true}, http.StatusBadRequest)
	if r := call(testRequest{method: http.MethodGet, path: prefix + "unexpected"}, http.StatusNotFound); !strings.HasPrefix(r.Header().Get("Content-Type"), "application/json") {
		t.Fatal("unknown member of the route family did not return a JSON 404")
	}
	for _, verb := range []string{"set", "delete"} {
		call(testRequest{method: http.MethodPost, path: "/api/v1/user-llm-credential/" + verb, origin: origin, idem: "legacy-" + verb, body: setBody, session: true}, http.StatusNotFound)
	}

	type status struct {
		GatewayID  string `json:"gatewayId"`
		Configured bool   `json:"configured"`
		Revision   uint64 `json:"revision"`
	}
	requireStatus := func(configured bool, revision uint64) {
		t.Helper()
		result := call(testRequest{method: http.MethodGet, path: prefix + "status", session: true}, http.StatusOK)
		var reply struct {
			Code  string   `json:"code"`
			Data  []status `json:"data"`
			Total int      `json:"total"`
		}
		if err := json.Unmarshal(result.Body.Bytes(), &reply); err != nil || reply.Code != "ok" || len(reply.Data) != 5 || reply.Total != 5 {
			t.Fatalf("invalid model key status list: %+v, %v", reply, err)
		}
		if !slices.Contains(reply.Data, status{"personal-openai", configured, revision}) {
			t.Fatalf("incorrect OpenAI state: %+v", reply.Data)
		}
	}
	requireStatus(false, 0)

	set := testRequest{http.MethodPost, prefix + "set", origin, "set-key", setBody, true}
	call(set, http.StatusOK)
	if replay := call(set, http.StatusOK); replay.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatal("repeating a set request did not replay the receipt")
	}
	set.idem = "stale-set"
	call(set, http.StatusConflict)
	requireStatus(true, 1)
	call(testRequest{http.MethodPost, prefix + "delete", origin, "delete-key", `{"gatewayId":"personal-openai","expectedRevision":1}`, true}, http.StatusOK)
	requireStatus(false, 2)
}
