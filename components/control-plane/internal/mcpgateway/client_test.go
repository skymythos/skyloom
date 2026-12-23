package mcpgateway

import (
	"context"
	"encoding/json"
	"errors"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientManagementContract(t *testing.T) {
	var server *httptest.Server
	paths := map[string]bool{}
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer service-secret" || r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
			t.Error("management request lacks authorization")
		}
		paths[r.URL.Path] = true
		switch r.URL.Path {
		case "/v1/bindings":
			if err := json.NewEncoder(w).Encode(api.Prepared{ConnectionID: strings.Repeat("a", 64), URL: server.URL + "/mcp/" + strings.Repeat("a", 64), Headers: map[string]string{"Authorization": "Bearer lease"}}); err != nil {
				t.Error(err)
			}
		case "/v1/discover":
			writeGatewayTestBody(t, w, `{"connectionId":"conn","tools":[],"authStatus":"authorized"}`)
		case "/v1/call":
			writeGatewayTestBody(t, w, `{"content":[{"type":"text","text":"done"}]}`)
		case "/v1/oauth/begin":
			writeGatewayTestBody(t, w, `{"url":"https://auth.example/authorize"}`)
		case "/v1/oauth/complete":
			writeGatewayTestBody(t, w, `{"returnTo":"/marketplace"}`)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer server.Close()
	client, err := New(server.URL, "service-secret")
	if err != nil {
		t.Fatal(err)
	}
	binding := api.BindingRequest{OwnerUserID: "alice", WorkspaceID: "workspace", EnvironmentID: "dev", AssetID: "asset", Version: "1", Source: api.Source{Type: "remote_mcp", URL: "https://upstream.example"}}
	prepared, err := client.Prepare(t.Context(), binding)
	if err != nil || prepared.ConnectionID != strings.Repeat("a", 64) {
		t.Fatalf("prepare=%v %v", prepared, err)
	}
	discovered, err := client.Discover(t.Context(), binding)
	if err != nil || discovered.AuthStatus != "authorized" {
		t.Fatal(err)
	}
	if raw, err := client.Call(t.Context(), api.CallRequest{Binding: binding, Name: "tool", Arguments: json.RawMessage(`{}`)}); err != nil || !json.Valid(raw) {
		t.Fatal(err)
	}
	if _, err = client.BeginOAuth(t.Context(), api.OAuthBeginRequest{ConnectionID: "conn"}); err != nil {
		t.Fatal(err)
	}
	if _, err = client.CompleteOAuth(t.Context(), api.OAuthCallback{State: "state", Code: "code"}); err != nil {
		t.Fatal(err)
	}
	if err = client.RevokeOAuth(t.Context(), api.ConnectionRequest{ConnectionID: "conn"}); err != nil {
		t.Fatal(err)
	}
	if err = client.Policy(t.Context(), api.PolicyRequest{ConnectionID: "conn"}); err != nil {
		t.Fatal(err)
	}
	if len(paths) != 7 {
		t.Fatalf("paths=%v", paths)
	}
	if client.TrustedEndpoint("https://evil.example/mcp") || client.TrustedEndpoint(server.URL+"/../other") {
		t.Fatal("untrusted endpoint accepted")
	}
}
func TestClientBoundsAndSanitizesFailures(t *testing.T) {
	for _, test := range []struct {
		name, body string
		status     int
		code       string
	}{
		{"auth", `{"code":"authorization_required","info":"upstream-secret"}`, 422, "authorization_required"},
		{"unknown", `{"code":"secret","info":"upstream-secret"}`, 500, ""},
		{"invalidJSON", `upstream-secret`, 500, ""},
		{"invalidSuccess", `upstream-secret`, 200, ""},
		{"untrustedURL", `{"url":"https://attacker.example/mcp"}`, 200, ""},
		{"large", strings.Repeat("s", maxBody+1), 200, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(test.status)
				writeGatewayTestBody(t, w, test.body)
			}))
			defer server.Close()
			client, _ := New(server.URL, "secret")
			_, err := client.Prepare(t.Context(), api.BindingRequest{})
			if err == nil || strings.Contains(err.Error(), "upstream-secret") {
				t.Fatalf("unsafe failure=%v", err)
			}
			if test.code == "" {
				return
			}
			var failure *Failure
			if !errors.As(err, &failure) || failure.Code != test.code {
				t.Fatal(err)
			}
		})
	}
}
func TestClientRejectsConfigurationRedirectAndCancellation(t *testing.T) {
	for _, base := range []string{"", ":bad", "ftp://host", "http://user:pass@host", "http://host?q=secret", "http://host#fragment"} {
		if _, err := New(base, "token"); err == nil {
			t.Fatalf("accepted %q", base)
		}
	}
	if _, err := New("http://host", ""); err == nil {
		t.Fatal("accepted empty token")
	}
	var client *Client
	if _, err := client.Discover(t.Context(), api.BindingRequest{}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://attacker.example", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	client, _ = New(server.URL, "secret")
	if _, err := client.Discover(t.Context(), api.BindingRequest{}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := client.Discover(ctx, api.BindingRequest{}); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	if _, err := client.Call(t.Context(), api.CallRequest{Arguments: json.RawMessage(`invalid`)}); err == nil {
		t.Fatal("accepted invalid arguments")
	}
}
func TestSourceCompatibilityAndRuntimeRedaction(t *testing.T) {
	for _, test := range []struct {
		raw        string
		required   bool
		kind, auth string
	}{
		{`{"mcpServers":{"tools":{"url":"https://upstream"}}}`, false, "remote_mcp", "none"},
		{`{"mcpServers":{"tools":{"url":"https://upstream","headers":{"Authorization":"secret"}}}}`, false, "remote_mcp", "header"},
		{`{"mcpServers":{"tools":{"type":"openapi","document":"openapi: 3.1.0","auth":{"type":"oauth"}}}}`, true, "openapi", "oauth"},
	} {
		name, source, err := ParseSource([]byte(test.raw))
		if err != nil || name != "tools" || source.Type != test.kind || source.Auth.Type != test.auth || RequiresGateway([]byte(test.raw)) != test.required {
			t.Fatalf("source=%v err=%v", source, err)
		}
	}
	if _, _, err := ParseSource([]byte(`{}`)); err == nil || !RequiresGateway([]byte(`{}`)) {
		t.Fatal("invalid source accepted")
	}
	raw, err := RuntimeContent("tools", api.Prepared{URL: "https://gateway/mcp", Headers: map[string]string{"Authorization": "lease"}})
	if err != nil || strings.Contains(string(raw), "upstream") || !strings.Contains(string(raw), "lease") {
		t.Fatal(string(raw), err)
	}
}

func writeGatewayTestBody(t *testing.T, w http.ResponseWriter, body string) {
	t.Helper()
	if _, err := w.Write([]byte(body)); err != nil {
		t.Error(err)
	}
}
