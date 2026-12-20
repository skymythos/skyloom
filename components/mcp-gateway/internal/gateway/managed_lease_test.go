package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/oauth"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func managedBinding() api.BindingRequest {
	request := binding()
	request.Source.AllowedTools = nil
	request.ManagedScope = &api.ManagedToolScope{
		WorkspaceID: request.WorkspaceID, SessionID: "session", ServerName: "gateway-server",
		DefaultPolicy: "deny", ToolPolicies: map[string]string{"write": "ask"},
	}
	return request
}

func managedPolicyFixture(t *testing.T, s *Service, decide func(api.ManagedToolCall, *api.BuiltinPolicy)) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request api.BuiltinPolicyRequest
		if r.URL.Path != api.BuiltinPolicyPath || r.Method != http.MethodPost ||
			r.Header.Get("Authorization") != "Bearer "+s.config.ManagementToken ||
			json.NewDecoder(r.Body).Decode(&request) != nil || request.AssetID != "asset" {
			t.Error("wrong policy request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		policy := api.BuiltinPolicy{Enabled: true}
		if request.ManagedCall != nil {
			decide(*request.ManagedCall, &policy)
		}
		writeJSON(w, http.StatusOK, policy)
	}))
	t.Cleanup(server.Close)
	s.config.BuiltinURL = server.URL + api.BuiltinPolicyPath
	return server
}

func TestManagedHTTPLeaseAuthorizesEachCall(t *testing.T) {
	s, _, upstreamCalls := fixture(t)
	request := managedBinding()
	var decisions atomic.Int32
	var approval atomic.Bool
	digest := sha256.Sum256([]byte(`{"item":101,"value":"write"}`))
	want := api.ManagedToolCall{
		WorkspaceID: "ws", SessionID: "session", ServerName: "gateway-server", ToolName: "write",
		ArgumentsHash: hex.EncodeToString(digest[:]), RequiresApproval: true,
	}
	managedPolicyFixture(t, s, func(call api.ManagedToolCall, policy *api.BuiltinPolicy) {
		decisions.Add(1)
		if call.WorkspaceID != want.WorkspaceID || call.SessionID != want.SessionID ||
			call.ServerName != want.ServerName || call.ToolName != want.ToolName || !call.RequiresApproval {
			t.Errorf("wrong managed call context: %+v", call)
		}
		policy.ManagedCallAllowed = call == want && approval.CompareAndSwap(true, false)
	})
	prepared, err := s.Prepare(t.Context(), request)
	if err != nil || !strings.HasPrefix(prepared.Headers["Authorization"], "Bearer v4.") {
		t.Fatalf("prepare managed lease: %v", err)
	}
	discovered, err := s.Discover(t.Context(), request)
	if err != nil || len(discovered.Tools) != 1 || discovered.Tools[0].Name != "write" || decisions.Load() != 0 {
		t.Fatalf("management discovery = %#v, %v, decisions=%d", discovered, err, decisions.Load())
	}
	_, err = s.callBinding(t.Context(), api.CallRequest{Binding: request, Name: "read", Arguments: json.RawMessage(`{}`)})
	if !errors.Is(err, ErrForbidden) || decisions.Load() != 0 || upstreamCalls.Load() != 0 {
		t.Fatalf("management call bypassed static denial: %v", err)
	}

	client := &http.Client{Transport: headerTransport{base: http.DefaultTransport, headers: prepared.Headers}, Timeout: 10 * time.Second}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "managed-http"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint: prepared.URL, HTTPClient: client, DisableStandaloneSSE: true, MaxRetries: -1,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	tools, err := session.ListTools(t.Context(), nil)
	if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "write" || decisions.Load() != 0 {
		t.Fatalf("MCP discovery = %#v, %v, decisions=%d", tools, err, decisions.Load())
	}
	execute := func(tool string, arguments json.RawMessage) bool {
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: arguments})
		if err != nil {
			t.Logf("call %s: %v", tool, err)
		}
		return err == nil && !result.IsError
	}
	arguments := json.RawMessage(`{ "value": "write", "item": 101 }`)
	if execute("write", arguments) || decisions.Load() != 1 || upstreamCalls.Load() != 0 {
		t.Fatalf("unapproved managed call: decisions=%d upstream calls=%d", decisions.Load(), upstreamCalls.Load())
	}
	approval.Store(true)
	if execute("write", json.RawMessage(`{"value":"write","item":202}`)) || decisions.Load() != 2 || !approval.Load() || upstreamCalls.Load() != 0 {
		t.Fatal("changed arguments used a different call's approval")
	}

	var parallel sync.WaitGroup
	var succeeded atomic.Int32
	for range 2 {
		parallel.Go(func() {
			if execute("write", arguments) {
				succeeded.Add(1)
			}
		})
	}
	parallel.Wait()
	if succeeded.Load() != 1 || decisions.Load() != 4 || upstreamCalls.Load() != 1 {
		t.Fatalf("successful calls=%d, callback decisions=%d, upstream calls=%d", succeeded.Load(), decisions.Load(), upstreamCalls.Load())
	}
	if execute("read", json.RawMessage(`{}`)) || decisions.Load() != 4 || upstreamCalls.Load() != 1 {
		t.Fatal("static denial did not stop execution before the callback")
	}
}

func TestManagedSSELeaseRejectsOtherSessions(t *testing.T) {
	s, _, upstreamCalls := fixture(t)
	request := managedBinding()
	request.ManagedScope.ToolPolicies["write"] = "allow"
	var decisions atomic.Int32
	managedPolicyFixture(t, s, func(call api.ManagedToolCall, policy *api.BuiltinPolicy) {
		decisions.Add(1)
		policy.ManagedCallAllowed = !call.RequiresApproval && call.SessionID == "session" && call.ToolName == "write"
	})
	prepared, err := s.Prepare(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	session, wire := connectSSE(t, prepared)
	assertSSETools(t, session, "write")
	endpoint := wire.messageURL(t).String()

	for _, change := range []func(*api.BindingRequest){
		func(q *api.BindingRequest) { q.ManagedScope = nil },
		func(q *api.BindingRequest) { q.ManagedScope.SessionID = "other-session" },
		func(q *api.BindingRequest) { q.ManagedScope.ServerName = "other-server" },
		func(q *api.BindingRequest) { q.ManagedScope.ToolPolicies["write"] = "ask" },
	} {
		other := managedBinding()
		other.ManagedScope.ToolPolicies["write"] = "allow"
		change(&other)
		p, err := s.Prepare(t.Context(), other)
		if err != nil || p.ConnectionID != prepared.ConnectionID {
			t.Fatalf("prepare token for same connection: %v", err)
		}
		requestSSE(t, http.MethodPost, endpoint, p.Headers["Authorization"], "application/json", `{}`, "", http.StatusForbidden)
	}
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "write", Arguments: map[string]any{}})
	if err != nil || result.IsError || decisions.Load() != 1 || upstreamCalls.Load() != 1 {
		t.Fatalf("SSE result=%#v, err=%v, decisions=%d, upstream calls=%d", result, err, decisions.Load(), upstreamCalls.Load())
	}
}

func TestManagedOpenAPIAuthorizesAfterRequestValidation(t *testing.T) {
	s, _, _ := fixture(t)
	var decisions, upstreamCalls atomic.Int32
	var allow atomic.Bool
	var denyByEnterprise atomic.Bool
	policyServer := managedPolicyFixture(t, s, func(call api.ManagedToolCall, policy *api.BuiltinPolicy) {
		decisions.Add(1)
		if !call.RequiresApproval || call.ToolName != "update" {
			t.Errorf("wrong OpenAPI managed call: %+v", call)
		}
		policy.ManagedCallAllowed = allow.Load()
		if denyByEnterprise.Load() {
			policy.DeniedTools = []string{"update"}
		}
	})
	s.config.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodPost || r.URL.Path != "/items/101" || r.Header.Get("X-Api-Key") != "personal-secret" {
			t.Error("wrong OpenAPI request")
		}
		upstreamCalls.Add(1)
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
	})}
	request := managedBinding()
	request.ManagedScope.DefaultPolicy = "ask"
	request.Source.Type, request.Source.URL = "openapi", "http://api.test"
	request.Source.Document = `{"openapi":"3.1.0","info":{"title":"test","version":"1"},"paths":{"/items/{id}":{"post":{"operationId":"update","parameters":[{"in":"path","name":"id","required":true,"schema":{"type":"integer"}}],"responses":{"204":{"description":"ok"}}}}}}`
	execute := func(args json.RawMessage) error {
		_, err := s.callBinding(t.Context(), api.CallRequest{Binding: request, Name: "update", Arguments: args})
		return err
	}
	if err := execute(json.RawMessage(`{}`)); err == nil || decisions.Load() != 0 || upstreamCalls.Load() != 0 {
		t.Fatalf("invalid OpenAPI input used approval callback: %v", err)
	}
	args := json.RawMessage(`{"path":{"id":101}}`)
	if err := execute(args); !errors.Is(err, ErrForbidden) || decisions.Load() != 1 || upstreamCalls.Load() != 0 {
		t.Fatalf("old callback accepted managed OpenAPI call: %v", err)
	}
	allow.Store(true)
	denyByEnterprise.Store(true)
	if err := execute(args); !errors.Is(err, ErrForbidden) || decisions.Load() != 2 || upstreamCalls.Load() != 0 {
		t.Fatalf("managed authorization bypassed enterprise policy: %v", err)
	}
	denyByEnterprise.Store(false)
	if err := execute(args); err != nil || decisions.Load() != 3 || upstreamCalls.Load() != 1 {
		t.Fatalf("authorized OpenAPI call failed: %v", err)
	}
	policyServer.Close()
	if err := execute(args); !errors.Is(err, ErrUpstream) || upstreamCalls.Load() != 1 {
		t.Fatalf("unavailable callback accepted managed call: %v", err)
	}
	s.config.BuiltinURL = ""
	request.ManagedScope.DefaultPolicy = "allow"
	if err := execute(args); !errors.Is(err, ErrForbidden) || upstreamCalls.Load() != 1 {
		t.Fatalf("missing callback accepted managed call: %v", err)
	}
	request.ManagedScope = nil
	if err := execute(args); err != nil || upstreamCalls.Load() != 2 {
		t.Fatalf("unmanaged OpenAPI call changed without callback: %v", err)
	}
}

func TestManagedLeaseValidationAndOAuthIsolation(t *testing.T) {
	s, _, _ := fixture(t)
	s.config.Client = &http.Client{Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{"access_token":"token","token_type":"Bearer"}`)),
		}, nil
	})}
	s.oauth = oauth.New(s.config.Store, s.config.Client, s.checkURL)
	request := managedBinding()
	request.Source = api.Source{
		Type: "openapi", URL: "http://api.test", Document: previewDocument,
		Auth: api.Authentication{Type: "oauth", OAuth: &api.OAuthConfig{
			ClientID: "client", AuthorizationURL: "https://auth.test/authorize", TokenURL: "https://auth.test/token",
		}},
	}
	base := request
	base.ManagedScope = nil
	unmanaged, err := s.Prepare(t.Context(), base)
	if err != nil {
		t.Fatal(err)
	}
	authorizeSSEFixture(t, s, unmanaged.ConnectionID)

	for _, change := range []func(*api.ManagedToolScope){
		func(scope *api.ManagedToolScope) { scope.WorkspaceID = "other-workspace" },
		func(scope *api.ManagedToolScope) { scope.SessionID = "" },
		func(scope *api.ManagedToolScope) { scope.DefaultPolicy = "" },
		func(scope *api.ManagedToolScope) { scope.ToolPolicies["write"] = "prompt" },
		func(scope *api.ManagedToolScope) { scope.ToolPolicies["bad name"] = "allow" },
	} {
		invalid := request
		invalid.ManagedScope = managedBinding().ManagedScope
		change(invalid.ManagedScope)
		if _, err := s.Prepare(t.Context(), invalid); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid managed scope accepted: %+v, %v", invalid.ManagedScope, err)
		}
	}
	prepared, err := s.Prepare(t.Context(), request)
	if err != nil || prepared.ConnectionID != unmanaged.ConnectionID || prepared.AuthStatus != "authorized" {
		t.Fatalf("managed scope changed OAuth identity: %#v, %v", prepared, err)
	}
	stored, _, err := s.load(t.Context(), unmanaged.ConnectionID)
	if err != nil || stored.Binding.ManagedScope != nil {
		t.Fatalf("managed scope reached storage: %v", err)
	}
	if _, ok := s.verifyLease(unmanaged.ConnectionID, strings.Replace(prepared.Headers["Authorization"], "v4.", "v3.", 1)); ok {
		t.Fatal("changed token version verified")
	}
	if _, ok := s.verifyLease("wrong", prepared.Headers["Authorization"]); ok {
		t.Fatal("managed token verified for another connection")
	}
	if scope, ok := s.verifyLease(unmanaged.ConnectionID, unmanaged.Headers["Authorization"]); !ok || scope.managed != nil {
		t.Fatal("existing legacy token acquired a managed scope")
	}
	request.ManagedScope.DefaultPolicy = "allow"
	request.ManagedScope.ToolPolicies = nil
	if _, err := s.Prepare(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	old, ok := s.verifyLease(prepared.ConnectionID, prepared.Headers["Authorization"])
	if !ok || old.allows("read") || !old.allows("write") || old.managed.Policy("write") != "ask" {
		t.Fatal("new lease widened previously issued lease")
	}
}
