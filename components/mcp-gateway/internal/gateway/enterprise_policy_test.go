package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func enterpriseFixture(t *testing.T, s *Service) func(api.BuiltinPolicy, int) {
	t.Helper()
	var mu sync.Mutex
	policy := api.BuiltinPolicy{Builtin: true, Enabled: true}
	status := http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q api.BuiltinPolicyRequest
		if r.URL.Path != api.BuiltinPolicyPath || r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer "+s.config.ManagementToken || json.NewDecoder(r.Body).Decode(&q) != nil || q.AssetID != "asset" {
			t.Error("invalid enterprise policy request")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(policy)
	}))
	t.Cleanup(server.Close)
	s.config.BuiltinURL = server.URL + api.BuiltinPolicyPath
	return func(p api.BuiltinPolicy, code int) { mu.Lock(); defer mu.Unlock(); policy, status = p, code }
}

func TestEnterprisePolicyRevokesExistingRemoteBinding(t *testing.T) {
	s, _, calls := fixture(t)
	// 建立连接后才接入策略，模拟升级前已持久化的官方远端连接。
	p, err := s.Prepare(t.Context(), binding())
	if err != nil {
		t.Fatal(err)
	}
	set := enterpriseFixture(t, s)
	if _, err := s.call(t.Context(), p.ConnectionID, "read", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	set(api.BuiltinPolicy{Builtin: true, Enabled: false}, http.StatusOK)
	if _, err := s.tools(t.Context(), p.ConnectionID); !errors.Is(err, ErrForbidden) {
		t.Fatal("disabled catalog exposed", err)
	}
	if _, err := s.call(t.Context(), p.ConnectionID, "read", json.RawMessage(`{}`)); !errors.Is(err, ErrForbidden) {
		t.Fatal("disabled call allowed", err)
	}
	if calls.Load() != 1 {
		t.Fatal("revoked call reached upstream")
	}
	set(api.BuiltinPolicy{Builtin: true, Enabled: true, AllowedTools: []string{}}, http.StatusOK)
	if tools, err := s.tools(t.Context(), p.ConnectionID); err != nil || len(tools) != 0 {
		t.Fatal("empty scope ignored", err)
	}
	if _, err := s.call(t.Context(), p.ConnectionID, "read", json.RawMessage(`{}`)); !errors.Is(err, ErrForbidden) {
		t.Fatal("empty scope call allowed", err)
	}
	set(api.BuiltinPolicy{Builtin: false, Enabled: true}, http.StatusOK)
	if _, err := s.call(t.Context(), p.ConnectionID, "read", json.RawMessage(`{}`)); err != nil {
		t.Fatal("ordinary asset blocked", err)
	}
	set(api.BuiltinPolicy{}, http.StatusServiceUnavailable)
	if _, err := s.call(t.Context(), p.ConnectionID, "read", json.RawMessage(`{}`)); !errors.Is(err, ErrUpstream) {
		t.Fatal("policy outage failed open", err)
	}
}

func TestEnterprisePolicyIntersectsAllScopesAndSSE(t *testing.T) {
	s, _, calls := fixture(t)
	q := binding()
	q.Source.AllowedTools = nil
	set := enterpriseFixture(t, s)
	p, err := s.Prepare(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	session, _ := connectSSE(t, p)
	assertSSETools(t, session, "read", "write")
	set(api.BuiltinPolicy{Builtin: true, Enabled: true, AllowedTools: []string{"write"}}, http.StatusOK)
	assertSSETools(t, session, "write")
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "read", Arguments: map[string]any{}})
	if err == nil && !result.IsError {
		t.Fatal("old SSE catalog bypassed enterprise scope")
	}
	if calls.Load() != 0 {
		t.Fatal("revoked SSE call reached upstream")
	}
	setSSEPolicy(t, s, p.ConnectionID, []string{"read"}, true)
	assertSSETools(t, session)
	set(api.BuiltinPolicy{Builtin: true, Enabled: false}, http.StatusOK)
	if _, err := session.ListTools(t.Context(), nil); err == nil {
		t.Fatal("disabled SSE catalog exposed")
	}
}

func TestEnterprisePolicyRejectsMalformedResponses(t *testing.T) {
	for _, raw := range []string{`{}`, `{"builtin":false,"enabled":true}`, `{"builtin":true,"enabled":true,"allowedTools":["bad name"]}`, `{"builtin":false,"enabled":true,"allowedTools":null,"deniedTools":["bad name"]}`, `{"builtin":false,"enabled":true,"allowedTools":null,"deniedTools":"bad"}`, `{"builtin":true,"enabled":true,"allowedTools":null} {}`, strings.Repeat("x", 65537)} {
		if _, err := decodeEnterprisePolicy(strings.NewReader(raw)); !errors.Is(err, ErrUpstream) {
			t.Fatalf("malformed response accepted: %v", err)
		}
	}
}

func TestEnterprisePolicyEnforcesNonBuiltinDisableAllowAndDeny(t *testing.T) {
	s, _, calls := fixture(t)
	q := binding()
	q.Source.AllowedTools = nil
	p, err := s.Prepare(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	set := enterpriseFixture(t, s)
	set(api.BuiltinPolicy{Builtin: false, Enabled: true, AllowedTools: nil, DeniedTools: []string{"write"}}, http.StatusOK)
	tools, err := s.tools(t.Context(), p.ConnectionID)
	if err != nil || len(tools) != 1 || tools[0].Name != "read" {
		t.Fatalf("deniedTools not filtered: tools=%+v err=%v", tools, err)
	}
	if _, err := s.call(t.Context(), p.ConnectionID, "write", json.RawMessage(`{}`)); !errors.Is(err, ErrForbidden) {
		t.Fatalf("denied tool call allowed: %v", err)
	}
	if _, err := s.call(t.Context(), p.ConnectionID, "read", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("allowed tool call failed: %v", err)
	}
	set(api.BuiltinPolicy{Builtin: false, Enabled: true, AllowedTools: []string{"write"}, DeniedTools: []string{"write"}}, http.StatusOK)
	if tools, err := s.tools(t.Context(), p.ConnectionID); err != nil || len(tools) != 0 {
		t.Fatalf("deny must override allow: tools=%+v err=%v", tools, err)
	}
	set(api.BuiltinPolicy{Builtin: false, Enabled: false, AllowedTools: nil}, http.StatusOK)
	if _, err := s.tools(t.Context(), p.ConnectionID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("disabled non-builtin exposed tools: %v", err)
	}
	if _, err := s.call(t.Context(), p.ConnectionID, "read", json.RawMessage(`{}`)); !errors.Is(err, ErrForbidden) {
		t.Fatalf("disabled non-builtin allowed call: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("unexpected upstream calls: %d", calls.Load())
	}
}

func TestValidBuiltinURLAcceptsPolicyAndLegacyPaths(t *testing.T) {
	for _, good := range []string{
		"http://fusion-control-plane.fusion.svc:8080/internal/v1/builtin-mcp-policy",
		"https://cp.internal/internal/v1/builtin-mcp",
	} {
		if !validBuiltinURL(good) {
			t.Fatalf("expected valid builtin URL %q", good)
		}
	}
	for _, bad := range []string{
		"",
		"http://cp.internal/mcp",
		"http://cp.internal/internal/v1/builtin-mcp-policy?x=1",
		"http://user@cp.internal/internal/v1/builtin-mcp-policy",
		"file:///internal/v1/builtin-mcp-policy",
	} {
		if validBuiltinURL(bad) {
			t.Fatalf("accepted invalid builtin URL %q", bad)
		}
	}
}
