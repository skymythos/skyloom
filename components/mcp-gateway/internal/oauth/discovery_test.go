package oauth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func discoveredSource(endpoint string) api.Source {
	return api.Source{Type: "remote_mcp", URL: endpoint + "/mcp", Auth: api.Authentication{Type: "oauth", OAuth: &api.OAuthConfig{}}}
}

func TestDiscoveryChallengeAndRegistration(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mcp":
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer resource_metadata="%s/protected", scope="read write"`, server.URL))
			w.WriteHeader(401)
		case "/protected":
			_, _ = fmt.Fprintf(w, `{"resource":%q,"authorization_servers":[%q],"scopes_supported":["other"]}`, server.URL+"/mcp", server.URL+"/tenant")
		case "/.well-known/oauth-authorization-server/tenant":
			http.NotFound(w, r)
		case "/.well-known/openid-configuration/tenant":
			_, _ = fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"registration_endpoint":%q,"token_endpoint_auth_methods_supported":["none"],"code_challenge_methods_supported":["S256"]}`, server.URL+"/tenant", server.URL+"/authorize", server.URL+"/token", server.URL+"/register")
		case "/register":
			if r.Method != "POST" {
				t.Error(r.Method)
			}
			_, _ = fmt.Fprint(w, `{"client_id":"registered"}`)
		case "/token":
			_ = r.ParseForm()
			if r.Form.Get("client_id") != "registered" || r.Form.Get("resource") != server.URL+"/mcp" {
				t.Error(r.Form)
			}
			_, _ = fmt.Fprint(w, `{"access_token":"token","token_type":"Bearer"}`)
		default:
			t.Error("unexpected path", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	m := New(newStore(), server.Client(), allowURL)
	query := begin(t, m, "discovered", discoveredSource(server.URL))
	if query.Get("scope") != "read write" || query.Get("client_id") != "registered" {
		t.Fatal(query)
	}
	finish(t, m, query.Get("state"), "code")
}

func TestDiscoveryWellKnownAndOIDCAppend(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mcp":
			w.WriteHeader(401)
		case "/.well-known/oauth-protected-resource/mcp":
			http.NotFound(w, r)
		case "/.well-known/oauth-protected-resource":
			_, _ = fmt.Fprintf(w, `{"resource":%q,"authorization_servers":[%q],"scopes_supported":["read"]}`, server.URL+"/mcp", server.URL+"/tenant")
		case "/tenant/.well-known/openid-configuration":
			_, _ = fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"token_endpoint_auth_methods_supported":["client_secret_post"]}`, server.URL+"/tenant", server.URL+"/authorize", server.URL+"/token")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	m := New(newStore(), server.Client(), allowURL)
	source := discoveredSource(server.URL)
	source.Auth.OAuth.ClientID = "preset"
	source.Auth.OAuth.ClientSecret = "secret"
	query := begin(t, m, "wellknown", source)
	if query.Get("scope") != "read" {
		t.Fatal(query)
	}
	value, _, err := m.readGrant(context.Background(), "wellknown")
	if err != nil || value.Client.AuthMethod != "client_secret_post" {
		t.Fatal(value, err)
	}
}

func TestDiscoveryFailures(t *testing.T) {
	cases := []struct{ name, resource, metadata string }{
		{"resource mismatch", `{"resource":"https://wrong","authorization_servers":["ISSUER"]}`, ""},
		{"no issuer", `{"resource":"RESOURCE"}`, ""},
		{"issuer mismatch", `{"resource":"RESOURCE","authorization_servers":["ISSUER"]}`, `{"issuer":"https://wrong"}`},
		{"no registration", `{"resource":"RESOURCE","authorization_servers":["ISSUER"]}`, `{"issuer":"ISSUER","authorization_endpoint":"ISSUER/auth","token_endpoint":"ISSUER/token"}`},
		{"no S256", `{"resource":"RESOURCE","authorization_servers":["ISSUER"]}`, `{"issuer":"ISSUER","authorization_endpoint":"ISSUER/auth","token_endpoint":"ISSUER/token","code_challenge_methods_supported":["plain"]}`},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				text := test.metadata
				if strings.Contains(r.URL.Path, "oauth-protected-resource") {
					text = test.resource
				}
				text = strings.ReplaceAll(text, "RESOURCE", server.URL+"/mcp")
				text = strings.ReplaceAll(text, "ISSUER", server.URL)
				_, _ = fmt.Fprint(w, text)
			}))
			defer server.Close()
			m := New(newStore(), server.Client(), allowURL)
			if _, err := m.Begin(context.Background(), "id", discoveredSource(server.URL), "https://fusion.example/cb", "/"); err == nil {
				t.Fatal("expected discovery failure")
			}
		})
	}
}

func TestTokenAuthenticationMethods(t *testing.T) {
	for _, method := range []string{"client_secret_basic", "client_secret_post", "none"} {
		t.Run(method, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = r.ParseForm()
				id, secret, ok := r.BasicAuth()
				if method == "client_secret_basic" && (!ok || id != "client" || secret != "secret") {
					t.Error("bad basic auth")
				}
				if method == "client_secret_post" && r.Form.Get("client_secret") != "secret" {
					t.Error("bad post auth")
				}
				if method == "none" && (ok || r.Form.Has("client_secret")) {
					t.Error("unexpected credentials")
				}
				_, _ = fmt.Fprint(w, `{"access_token":"ok","token_type":"Bearer","expires_in":60}`)
			}))
			defer server.Close()
			m := New(newStore(), server.Client(), allowURL)
			config := clientConfig{ClientID: "client", ClientSecret: "secret", TokenURL: server.URL, AuthMethod: method}
			if _, err := m.exchange(context.Background(), config, url.Values{"grant_type": {"authorization_code"}}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestEndpointAndHTTPFailures(t *testing.T) {
	m := New(newStore(), nil, func(string) error { return errors.New("blocked") })
	source := sourceFor("https://upstream.example")
	if _, err := m.configure(context.Background(), source, "https://fusion.example/cb"); err == nil {
		t.Fatal("URL policy bypass")
	}
	source.Auth.OAuth = nil
	if _, err := m.configure(context.Background(), source, "https://fusion.example/cb"); err == nil {
		t.Fatal("missing config accepted")
	}
	for _, endpoint := range []string{"", "://bad", "file:///etc/passwd", "https://u:p@host/", "https://host/#fragment"} {
		if err := m.validateURL(endpoint); err == nil {
			t.Fatal(endpoint)
		}
	}
	if err := New(newStore(), nil, nil).validateURL("https://host"); err == nil {
		t.Fatal("policy missing")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "/ok", http.StatusFound)
		case "/large":
			_, _ = fmt.Fprint(w, strings.Repeat("x", (1<<20)+1))
		default:
			_, _ = fmt.Fprint(w, "not json")
		}
	}))
	defer server.Close()
	m = New(newStore(), server.Client(), allowURL)
	for _, path := range []string{"/redirect", "/large", "/invalid"} {
		var value any
		if err := m.getJSON(context.Background(), server.URL+path, &value); err == nil {
			t.Fatal(path)
		}
	}
	server.Close()
	var value any
	if err := m.getJSON(context.Background(), server.URL, &value); err == nil || errors.Is(err, ErrAuthorizationRequired) {
		t.Fatal(err)
	}
}

func TestAuthenticationSelection(t *testing.T) {
	cases := []struct {
		methods      []string
		secret, want string
	}{
		{nil, "secret", "client_secret_basic"}, {nil, "", "none"}, {[]string{"client_secret_basic"}, "secret", "client_secret_basic"}, {[]string{"client_secret_post"}, "secret", "client_secret_post"}, {[]string{"none"}, "", "none"},
	}
	for _, test := range cases {
		got, err := selectAuthMethod(test.methods, test.secret)
		if err != nil || got != test.want {
			t.Fatal(got, err)
		}
	}
	if _, err := selectAuthMethod([]string{"private_key_jwt"}, "secret"); err == nil {
		t.Fatal("unsupported accepted")
	}
	for _, callback := range []string{"http://localhost:8000/callback", "http://127.0.0.1/cb", "http://[::1]/cb"} {
		if !validCallback(callback) {
			t.Fatal(callback)
		}
	}
	for _, callback := range []string{"https://user@host/cb", "https://host/cb#fragment", "://bad"} {
		if validCallback(callback) {
			t.Fatal(callback)
		}
	}
}
