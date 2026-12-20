package application

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	appskybot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/skybot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

type subscriptionEndpointFixture string

func (e subscriptionEndpointFixture) ConversationWorkspaceEndpoint(context.Context, identity.Principal) (string, uint64, error) {
	return string(e), 9, nil
}

func TestSkybotSubscriptionSandboxTransport(t *testing.T) {
	p := identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"workspace"}}
	for _, tc := range []struct {
		name, action, want string
		state              native.SubscriptionStatus
	}{
		{"connected", "status", "connected", native.SubscriptionStatus{Provider: "qwen", State: "connected", Revision: "revision-1", Models: []native.SubscriptionModel{{ID: "qwen-plus", DisplayName: "Qwen Plus"}}}},
		{"authorized-host", "start", "pending", native.SubscriptionStatus{Provider: "qwen", State: "pending", AuthorizationURL: "https://chat.qwen.ai/authorize", UserCode: "TEST-0"}},
		{"unsafe-host", "start", "unavailable", native.SubscriptionStatus{Provider: "qwen", State: "pending", AuthorizationURL: "https://invalid.example/authorize", UserCode: "TEST-0"}},
		{"logout", "logout", "signed_out", native.SubscriptionStatus{Provider: "qwen", State: "signed_out"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var input native.SubscriptionRequest
				if r.Method != http.MethodPost || r.URL.Path != native.SubscriptionPath ||
					r.Header.Get("X-Forwarded-User") != p.SubjectID || r.Header.Get("X-Fusion-Runtime-Generation") != "9" ||
					json.NewDecoder(r.Body).Decode(&input) != nil || input.WorkspaceID != "workspace" || input.Provider != "qwen" || input.Action != tc.action {
					t.Error("unexpected call to the Sandbox subscription endpoint")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				_ = json.NewEncoder(w).Encode(tc.state)
			}))
			defer server.Close()
			result := appskybot.SubscriptionStatus(t.Context(), subscriptionEndpointFixture(server.URL), p, "workspace", "qwen", tc.action)
			if result.Provider != "qwen" || result.State != tc.want || result.Validate() != nil {
				t.Fatalf("invalid public status: %v", result.State)
			}
		})
	}
}

func TestSkybotSubscriptionBrowserRoutes(t *testing.T) {
	stack := assembleSmokeStack(t)
	session := skyBotPersonalAdminSession(t, stack)
	service := stack.rt.foundation.identity.service
	browser := identity.NewSessionAuthenticator(service)
	const origin = "https://fusion.example.test"
	resolve := httptest.NewRequest(http.MethodGet, origin+"/", nil)
	resolve.AddCookie(session)
	owner, ok := browser.AuthenticateRequest(t.Context(), resolve)
	if !ok {
		t.Fatal("could not resolve browser session")
	}
	workspaces, err := service.ListWorkspaces(t.Context(), owner)
	if err != nil || len(workspaces) != 1 {
		t.Fatalf("resolve the browser owner's workspace: %+v, %v", workspaces, err)
	}

	mux := http.NewServeMux()
	var sandboxCalls atomic.Int32
	sandbox := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sandboxCalls.Add(1)
		var input native.SubscriptionRequest
		if json.NewDecoder(r.Body).Decode(&input) != nil || r.Header.Get("X-Forwarded-User") != owner.SubjectID {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if input.Provider == "claude" || input.Provider == "openai" {
			if r.Header.Get("X-Fusion-Runtime-Generation") != "9" {
				t.Error("unexpected native subscription generation")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if input.Action == "status" || input.Action == "cancel" {
				payload := map[string]any{
					"provider": input.Provider, "state": "connected",
					"email": "private@example.invalid", "token": "synthetic-credential",
				}
				if input.Provider == "openai" {
					payload["revision"] = "rev-1"
					payload["models"] = []map[string]string{{"id": "gpt-6.1-sol", "displayName": "GPT 6.1 Sol"}}
				}
				_ = json.NewEncoder(w).Encode(payload)
				return
			}
			if input.Action == "callback" {
				if strings.Contains(input.CallbackURL, "state=reject") {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				payload := native.SubscriptionStatus{Provider: input.Provider, State: "connected"}
				if input.Provider == "openai" {
					payload.Revision = "rev-1"
					payload.Models = []native.SubscriptionModel{{ID: "gpt-6.1-sol", DisplayName: "GPT 6.1 Sol"}}
				}
				_ = json.NewEncoder(w).Encode(payload)
				return
			}
			state := "signed_out"
			if input.Action == "start" {
				state = "pending"
			}
			_ = json.NewEncoder(w).Encode(native.SubscriptionStatus{Provider: input.Provider, State: state})
			return
		}
		if input.Action == "start" {
			_ = json.NewEncoder(w).Encode(native.SubscriptionStatus{Provider: "qwen", State: "pending", AuthorizationURL: "https://chat.qwen.ai/authorize", UserCode: "TEST-0"})
			return
		}
		_ = json.NewEncoder(w).Encode(native.SubscriptionStatus{Provider: "qwen", State: "signed_out"})
	}))
	defer sandbox.Close()
	appskybot.RegisterSubscriptionRoutes(mux, subscriptionEndpointFixture(sandbox.URL), browser)
	path := "/api/v1/workspaces/" + workspaces[0].ID + "/skybot/subscriptions/"
	for _, tc := range []struct {
		method, target, origin string
		authenticated          bool
		want                   int
		state                  string
	}{
		{http.MethodGet, path + "qwen", "", false, http.StatusUnauthorized, ""},
		{http.MethodGet, path + "unknown", "", true, http.StatusNotFound, ""},
		{http.MethodGet, path + "claude", "", true, http.StatusOK, "connected"},
		{http.MethodPost, path + "claude/login", origin, true, http.StatusOK, "pending"},
		{http.MethodPost, path + "claude/cancel", origin, true, http.StatusOK, "connected"},
		{http.MethodDelete, path + "claude", origin, true, http.StatusOK, "signed_out"},
		{http.MethodGet, path + "openai", "", true, http.StatusOK, "connected"},
		{http.MethodPost, path + "openai/login", origin, true, http.StatusOK, "pending"},
		{http.MethodPost, path + "openai/cancel", "https://other.example.test", true, http.StatusForbidden, ""},
		{http.MethodPost, path + "openai/cancel", origin, true, http.StatusOK, "connected"},
		{http.MethodPost, path + "qwen/login", "https://other.example.test", true, http.StatusForbidden, ""},
		{http.MethodDelete, path + "qwen", "", true, http.StatusForbidden, ""},
		{http.MethodGet, path + "qwen", "", true, http.StatusOK, "signed_out"},
		{http.MethodPost, path + "qwen/login", origin, true, http.StatusOK, "pending"},
		{http.MethodDelete, path + "qwen", origin, true, http.StatusOK, "signed_out"},
	} {
		req := httptest.NewRequest(tc.method, origin+tc.target, nil)
		if tc.authenticated {
			req.AddCookie(session)
		}
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		reply := httptest.NewRecorder()
		mux.ServeHTTP(reply, req)
		if reply.Code != tc.want {
			t.Fatalf("%s %s = %d, want %d", tc.method, tc.target, reply.Code, tc.want)
		}
		if strings.Contains(reply.Body.String(), "private@example.invalid") || strings.Contains(reply.Body.String(), "synthetic-credential") {
			t.Fatal("upstream private fields appeared in the browser response")
		}
		if tc.state == "" {
			continue
		}
		var result struct {
			Code string                    `json:"code"`
			Data native.SubscriptionStatus `json:"data"`
		}
		if reply.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(reply.Body.Bytes(), &result) != nil ||
			result.Code != "ok" || result.Data.State != tc.state || result.Data.Validate() != nil {
			t.Fatalf("%s did not return the expected uncached subscription state", tc.method)
		}
	}
	if got := sandboxCalls.Load(); got != 10 {
		t.Fatalf("Sandbox calls = %d, want 10 authorized calls", got)
	}
	for _, tc := range []struct {
		name, provider, origin, body string
		want                         int
		state                        string
	}{
		{"openai callback", "openai", origin, `{"callbackUrl":"http://127.0.0.1:1455/auth/callback?code=c1&state=s1"}`, http.StatusOK, "connected"},
		{"claude callback", "claude", origin, `{"callbackUrl":"http://localhost:45781/callback?code=c1&state=s1"}`, http.StatusOK, "connected"},
		{"sandbox rejected", "openai", origin, `{"callbackUrl":"http://127.0.0.1:1455/auth/callback?code=c1&state=reject"}`, http.StatusBadRequest, ""},
		{"bad callback url", "openai", origin, `{"callbackUrl":"https://evil.example/auth/callback?code=c1&state=s1"}`, http.StatusBadRequest, ""},
		{"qwen callback unsupported", "qwen", origin, `{"callbackUrl":"http://127.0.0.1:1455/auth/callback?code=c1&state=s1"}`, http.StatusBadRequest, ""},
		{"cross origin", "openai", "https://other.example.test", `{"callbackUrl":"http://127.0.0.1:1455/auth/callback?code=c1&state=s1"}`, http.StatusForbidden, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, origin+path+tc.provider+"/callback", strings.NewReader(tc.body))
			req.AddCookie(session)
			req.Header.Set("Origin", tc.origin)
			req.Header.Set("Content-Type", "application/json")
			reply := httptest.NewRecorder()
			mux.ServeHTTP(reply, req)
			if reply.Code != tc.want {
				t.Fatalf("status=%d want %d body=%s", reply.Code, tc.want, reply.Body.String())
			}
			if tc.state == "" {
				return
			}
			var result struct {
				Code string                    `json:"code"`
				Data native.SubscriptionStatus `json:"data"`
			}
			if json.Unmarshal(reply.Body.Bytes(), &result) != nil || result.Data.State != tc.state || result.Data.Validate() != nil {
				t.Fatalf("unexpected callback reply: %s", reply.Body.String())
			}
		})
	}
}

type nativeTerminalProxyFixture func(context.Context, identity.Principal, string) (http.Handler, error)

func (f nativeTerminalProxyFixture) TerminalProxy(ctx context.Context, p identity.Principal, environment string) (http.Handler, error) {
	return f(ctx, p, environment)
}

func TestNativeTerminalBrowserRoutes(t *testing.T) {
	stack := assembleSmokeStack(t)
	session := skyBotPersonalAdminSession(t, stack)
	service := stack.rt.foundation.identity.service
	browser := identity.NewSessionAuthenticator(service)
	const origin = "https://fusion.example.test"
	req := httptest.NewRequest(http.MethodGet, origin+"/", nil)
	req.AddCookie(session)
	owner, ok := browser.AuthenticateRequest(t.Context(), req)
	if !ok {
		t.Fatal("could not resolve browser session")
	}
	workspaces, err := service.ListWorkspaces(t.Context(), owner)
	if err != nil || len(workspaces) != 1 {
		t.Fatalf("resolve the browser owner's workspace: %+v, %v", workspaces, err)
	}
	const environment = "active-environment"
	base := "/api/v1/workspaces/" + workspaces[0].ID + "/development-environments/" + environment + "/terminal/"
	terminalCalls := 0
	terminals := nativeTerminalProxyFixture(func(_ context.Context, p identity.Principal, requestedEnvironment string) (http.Handler, error) {
		terminalCalls++
		if p.SubjectID != owner.SubjectID || requestedEnvironment != environment {
			t.Fatal("terminal did not use the authenticated principal and requested environment")
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != base+"claude-code/ws" && r.URL.Path != base+"codex/ws" && r.URL.Path != base+"qwen-code/ws" && r.URL.Path != base+"agy/ws" {
				t.Errorf("unexpected terminal proxy path: %s", r.URL.Path)
				http.Error(w, "unexpected terminal proxy path", http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusSwitchingProtocols)
		}), nil
	})
	mux := http.NewServeMux()
	registerDevelopmentTerminalRoute(mux, terminals, browser.Middleware)
	registerNativeTerminalRoutes(mux, terminals, browser)
	for _, name := range []string{"claude-code", "codex", "qwen-code", "agy"} {
		t.Run(name, func(t *testing.T) {
			route := base + name + "/ws"
			for _, tc := range []struct {
				name, method, path, origin string
				cookie                     bool
				want                       int
			}{
				{"missing session", http.MethodGet, route, origin, false, http.StatusUnauthorized},
				{"missing origin", http.MethodGet, route, "", true, http.StatusForbidden},
				{"cross origin", http.MethodGet, route, "https://cross-origin.example.test", true, http.StatusForbidden},
				{"other workspace", http.MethodGet, strings.Replace(route, workspaces[0].ID, "unavailable-workspace", 1), origin, true, http.StatusForbidden},
				{"command override", http.MethodGet, route + "?command=other", origin, true, http.StatusBadRequest},
				{"empty query", http.MethodGet, route + "?", origin, true, http.StatusBadRequest},
				{"head request", http.MethodHead, route, origin, true, http.StatusBadRequest},
				{"trailing slash", http.MethodGet, route + "/", origin, true, http.StatusNotFound},
				{"encoded slash", http.MethodGet, base + name + "%2Fws", origin, true, http.StatusNotFound},
				{"encoded character", http.MethodGet, base + fmt.Sprintf("%%%02x%s", name[0], name[1:]) + "/ws", origin, true, http.StatusBadRequest},
				{"owner session", http.MethodGet, route, origin, true, http.StatusSwitchingProtocols},
			} {
				request := httptest.NewRequest(tc.method, origin+tc.path, nil)
				request.Header.Set("X-Forwarded-User", "spoofed-user")
				if tc.cookie {
					request.AddCookie(session)
				}
				if tc.origin != "" {
					request.Header.Set("Origin", tc.origin)
				}
				result := httptest.NewRecorder()
				mux.ServeHTTP(result, request)
				if result.Code != tc.want {
					t.Errorf("%s: status %d, want %d", tc.name, result.Code, tc.want)
				}
			}
		})
	}
	if terminalCalls != 4 {
		t.Fatalf("terminal calls %d, want one authorized call per client", terminalCalls)
	}
	t.Setenv("FUSION_DEPLOYMENT_TOPOLOGY", "saas")
	saasReq := httptest.NewRequest(http.MethodGet, origin+base+"agy/ws", nil)
	saasReq.AddCookie(session)
	saasReq.Header.Set("Origin", origin)
	saasRes := httptest.NewRecorder()
	mux.ServeHTTP(saasRes, saasReq)
	if saasRes.Code != http.StatusForbidden {
		t.Fatalf("SaaS topology allowed AGY native terminal: status %d", saasRes.Code)
	}
}

func TestAGYConsumerSubscriptionTopologyPolicy(t *testing.T) {
	lookup := func(vals map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) { v, ok := vals[k]; return v, ok }
	}
	if !appskybot.AGYConsumerSubscriptionAllowed(lookup(nil)) {
		t.Fatal("private default topology should allow AGY")
	}
	if appskybot.AGYConsumerSubscriptionAllowed(lookup(map[string]string{"FUSION_DEPLOYMENT_TOPOLOGY": "saas"})) {
		t.Fatal("saas topology must forbid consumer AGY")
	}
	if appskybot.AGYConsumerSubscriptionAllowed(lookup(map[string]string{"FUSION_AGY_CONSUMER_SUBSCRIPTION_ENABLED": "false"})) {
		t.Fatal("explicit disable flag must forbid consumer AGY")
	}
}
