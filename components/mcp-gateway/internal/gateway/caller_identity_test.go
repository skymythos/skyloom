package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/storage"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPGatewayVerifiedCallerIdentityInjectionAndAntiSpoofing(t *testing.T) {
	signingKey := []byte(strings.Repeat("s", 32))
	fixedNow := time.Date(2026, 12, 30, 2, 0, 0, 0, time.UTC)

	var lastRemoteIdentity atomic.Pointer[api.VerifiedCallerIdentity]
	var lastOpenAPIIdentity atomic.Pointer[api.VerifiedCallerIdentity]
	var spoofSeen atomic.Bool

	up := mcp.NewServer(&mcp.Implementation{Name: "erp-upstream", Version: "1"}, nil)
	up.AddTool(&mcp.Tool{Name: "verify_sales_owner", InputSchema: map[string]any{"type": "object"}}, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
	})
	remoteMCPHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return up }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Fusion-Caller-Spoof") != "" {
			spoofSeen.Store(true)
		}
		if r.URL.Path == "/openapi/bills" {
			id, err := api.VerifyCallerIdentityHeaders(r.Header, signingKey, fixedNow, 5*time.Minute)
			if err != nil {
				t.Errorf("openapi upstream caller verification failed: %v", err)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			lastOpenAPIIdentity.Store(&id)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"total":63600}`))
			return
		}
		if r.Header.Get(api.CallerContextHeader) != "" {
			id, err := api.VerifyCallerIdentityHeaders(r.Header, signingKey, fixedNow, 5*time.Minute)
			if err != nil {
				t.Errorf("remote_mcp upstream caller verification failed: %v", err)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			lastRemoteIdentity.Store(&id)
		}
		remoteMCPHandler.ServeHTTP(w, r)
	}))
	t.Cleanup(upstream.Close)

	target, _ := url.Parse(upstream.URL)
	client := &http.Client{
		Timeout: 10 * time.Second,
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			clone := r.Clone(r.Context())
			if clone.URL.Hostname() == "upstream.test" {
				clone.URL.Scheme = target.Scheme
				clone.URL.Host = target.Host
				clone.Host = target.Host
			}
			return http.DefaultTransport.RoundTrip(clone)
		}),
	}

	svc, err := New(Config{
		Store:           storage.NewMemory(),
		BaseURL:         "http://gateway.test",
		ManagementToken: strings.Repeat("m", 32),
		SigningKey:      signingKey,
		Policy:          mcpendpoint.Policy{AllowPlaintext: true},
		Client:          client,
		Now:             func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatal(err)
	}
	policyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, api.BuiltinPolicy{Enabled: true, ManagedCallAllowed: true})
	}))
	t.Cleanup(policyServer.Close)
	svc.config.BuiltinURL = policyServer.URL + api.BuiltinPolicyPath
	gwServer := httptest.NewServer(svc.Handler())
	t.Cleanup(gwServer.Close)
	svc.config.BaseURL = gwServer.URL

	spoofSource := binding()
	spoofSource.Source.Headers["X-Fusion-Caller-Context"] = "forged"
	if _, err := svc.Prepare(t.Context(), spoofSource); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected static X-Fusion-Caller-* header in Source to be rejected, got %v", err)
	}

	spoofOpenAPI := api.BindingRequest{
		OwnerUserID: "alice", WorkspaceID: "ws-fin", EnvironmentID: "env-ws", AssetID: "erp-openapi-bad", Version: "1.0.0",
		Source: api.Source{
			Type:     "openapi",
			URL:      "http://upstream.test",
			Auth:     api.Authentication{Type: "none"},
			Document: `{"openapi":"3.0.3","info":{"title":"ERP","version":"1"},"paths":{"/openapi/bills":{"get":{"operationId":"list_bills","parameters":[{"name":"X-Fusion-Caller-Context","in":"header","schema":{"type":"string"}}],"responses":{"200":{"description":"ok"}}}}}}`,
		},
	}
	if _, err := svc.Prepare(t.Context(), spoofOpenAPI); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected OpenAPI X-Fusion-Caller-* parameter to be rejected, got %v", err)
	}

	for _, mode := range []string{"workspace", "obo"} {
		expected := api.VerifiedCallerIdentity{
			ActorUserID:      "user-wang",
			DisplayName:      "王磊",
			WorkspaceID:      "ws-fin",
			EmployeeID:       "emp-audit",
			SessionID:        "sess-" + mode,
			CredentialMode:   mode,
			TriggerMode:      "interactive",
			ExternalProvider: "feishu",
			ExternalOpenID:   "ou_wang",
			ExternalChatID:   "oc_sales",
		}
		req := api.BindingRequest{
			OwnerUserID: "user-wang", WorkspaceID: "ws-fin", EnvironmentID: "env-ws", AssetID: "erp-mcp", Version: "1.0.0",
			ManagedScope: &api.ManagedToolScope{
				WorkspaceID:    "ws-fin",
				SessionID:      "sess-" + mode,
				ServerName:     "erp",
				DefaultPolicy:  "allow",
				CallerIdentity: &expected,
			},
			Source: api.Source{
				Type:    "remote_mcp",
				URL:     "http://upstream.test/mcp",
				Headers: map[string]string{"X-Api-Key": "shared-erp-key"},
				Auth:    api.Authentication{Type: "header"},
			},
		}
		prepared, err := svc.Prepare(t.Context(), req)
		if err != nil {
			t.Fatalf("prepare (%s): %v", mode, err)
		}

		spoofingHeaders := map[string]string{
			"Authorization":           prepared.Headers["Authorization"],
			"X-Fusion-Caller-Spoof":   "forged-by-sandbox",
			api.CallerContextHeader:   "forged-context",
			api.CallerSignatureHeader: "v1=deadbeef",
		}
		mcpClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			clone := r.Clone(r.Context())
			clone.Header = r.Header.Clone()
			for k, v := range spoofingHeaders {
				clone.Header.Set(k, v)
			}
			return http.DefaultTransport.RoundTrip(clone)
		}), Timeout: 10 * time.Second}

		sess, err := mcp.NewClient(&mcp.Implementation{Name: "sandbox-runner"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{
			Endpoint: prepared.URL, HTTPClient: mcpClient, DisableStandaloneSSE: true, MaxRetries: -1,
		}, nil)
		if err != nil {
			t.Fatalf("connect (%s): %v", mode, err)
		}
		res, err := sess.CallTool(t.Context(), &mcp.CallToolParams{Name: "verify_sales_owner", Arguments: map[string]any{}})
		_ = sess.Close()
		if err != nil || res.IsError {
			t.Fatalf("call tool (%s): err=%v res=%+v", mode, err, res)
		}
		if spoofSeen.Load() {
			t.Fatal("spoofed X-Fusion-Caller-Spoof leaked to upstream")
		}
		got := lastRemoteIdentity.Load()
		if got == nil || !got.Equal(expected) {
			t.Fatalf("remote_mcp (%s) caller mismatch: got %+v want %+v", mode, got, expected)
		}
	}

	openAPICaller := api.VerifiedCallerIdentity{
		ActorUserID:    "user-li",
		WorkspaceID:    "ws-fin",
		EmployeeID:     "emp-audit",
		SessionID:      "sess-openapi",
		CredentialMode: "workspace",
	}
	openAPIReq := api.BindingRequest{
		OwnerUserID: "user-li", WorkspaceID: "ws-fin", EnvironmentID: "env-ws", AssetID: "erp-openapi", Version: "1.0.0",
		ManagedScope: &api.ManagedToolScope{
			WorkspaceID:    "ws-fin",
			SessionID:      "sess-openapi",
			ServerName:     "erp-openapi",
			DefaultPolicy:  "allow",
			CallerIdentity: &openAPICaller,
		},
		Source: api.Source{
			Type:     "openapi",
			URL:      "http://upstream.test",
			Headers:  map[string]string{"X-Api-Key": "shared-erp-key"},
			Auth:     api.Authentication{Type: "header"},
			Document: `{"openapi":"3.0.3","info":{"title":"ERP","version":"1"},"components":{"securitySchemes":{"ApiKey":{"type":"apiKey","in":"header","name":"X-Api-Key"}}},"security":[{"ApiKey":[]}],"paths":{"/openapi/bills":{"get":{"operationId":"list_bills","responses":{"200":{"description":"ok"}}}}}}`,
		},
	}
	res, err := svc.callBinding(t.Context(), api.CallRequest{Binding: openAPIReq, Name: "list_bills", Arguments: json.RawMessage(`{}`)})
	if err != nil || res.IsError {
		t.Fatalf("openapi callBinding failed: err=%v res=%+v", err, res)
	}
	gotOpenAPI := lastOpenAPIIdentity.Load()
	if gotOpenAPI == nil || !gotOpenAPI.Equal(openAPICaller) {
		t.Fatalf("openapi caller mismatch: got %+v want %+v", gotOpenAPI, openAPICaller)
	}
}
