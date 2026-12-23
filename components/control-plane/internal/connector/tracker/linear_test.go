package trackerconnector_test

import (
	"encoding/json"
	"errors"
	"fmt"
	trackerconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/tracker"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLinearProviderDefaults(t *testing.T) {
	provider := trackerconnector.NewLinearProvider(nil)
	if provider.ID() != trackerconnector.ProviderLinear || provider.DefaultBaseURL() != "https://linear.app" || provider.DefaultAPIBaseURL() != "https://api.linear.app/graphql" {
		t.Fatalf("defaults = %q, %q, %q", provider.ID(), provider.DefaultBaseURL(), provider.DefaultAPIBaseURL())
	}
}

func TestLinearValidateIssueURL(t *testing.T) {
	valid := []struct{ name, base, raw, key, canonical string }{
		{"no slug", "https://linear.app", "https://linear.app/acme/issue/ENG-123", "ENG-123", "https://linear.app/acme/issue/ENG-123"},
		{"with slug", "https://linear.app", "https://linear.app/acme/issue/ENG-123/fix-login", "ENG-123", "https://linear.app/acme/issue/ENG-123"},
		{"trailing slash", "https://linear.app", "https://linear.app/acme/issue/ENG-123/", "ENG-123", "https://linear.app/acme/issue/ENG-123"},
		{"custom domain", "https://linear.example", "https://linear.example/acme/issue/OPS-7", "OPS-7", "https://linear.example/acme/issue/OPS-7"},
		{"base path proxy", "https://linear.example/linear", "https://linear.example/linear/acme/issue/ENG-9/slug", "ENG-9", "https://linear.example/linear/acme/issue/ENG-9"},
		{"port authority", "https://linear.example:8443", "https://linear.example:8443/acme/issue/ENG-1", "ENG-1", "https://linear.example:8443/acme/issue/ENG-1"},
	}
	provider := trackerconnector.NewLinearProvider(nil)
	for _, test := range valid {
		t.Run(test.name, func(t *testing.T) {
			key, canonical, err := provider.ValidateIssueURL(trackerconnector.Connector{BaseURL: test.base}, test.raw)
			if err != nil || key != test.key || canonical != test.canonical {
				t.Fatalf("ValidateIssueURL() = %q, %q, %v", key, canonical, err)
			}
		})
	}
	invalid := []struct{ name, base, raw string }{
		{"http scheme", "https://linear.app", "http://linear.app/acme/issue/ENG-1"},
		{"external host", "https://linear.app", "https://evil.example/acme/issue/ENG-1"},
		{"userinfo", "https://linear.app", "https://user:pass@linear.app/acme/issue/ENG-1"},
		{"query", "https://linear.app", "https://linear.app/acme/issue/ENG-1?x=1"},
		{"fragment", "https://linear.app", "https://linear.app/acme/issue/ENG-1#c"},
		{"missing issue segment", "https://linear.app", "https://linear.app/acme/ENG-1"},
		{"lowercase key", "https://linear.app", "https://linear.app/acme/issue/eng-1"},
		{"short team key", "https://linear.app", "https://linear.app/acme/issue/A-1"},
		{"non-numeric issue", "https://linear.app", "https://linear.app/acme/issue/ENG-fix"},
		{"extra segments", "https://linear.app", "https://linear.app/acme/issue/ENG-1/slug/extra"},
		{"traversal workspace", "https://linear.app", "https://linear.app/../issue/ENG-1"},
		{"base path mismatch", "https://linear.example/linear", "https://linear.example/acme/issue/ENG-1"},
		{"wrong port", "https://linear.example:8443", "https://linear.example/acme/issue/ENG-1"},
		{"empty", "https://linear.app", ""},
	}
	for _, test := range invalid {
		t.Run(test.name, func(t *testing.T) {
			if _, _, err := provider.ValidateIssueURL(trackerconnector.Connector{BaseURL: test.base}, test.raw); !errors.Is(err, trackerconnector.ErrInvalid) {
				t.Fatalf("ValidateIssueURL() error = %v", err)
			}
		})
	}
}

func TestLinearGetIssueRequestAndMapping(t *testing.T) {
	var method, path, authorization, contentType string
	var body trackerconnector.LinearGraphQLRequest
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		method, path = request.Method, request.URL.Path
		authorization, contentType = request.Header.Get("Authorization"), request.Header.Get("Content-Type")
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"data":{"issue":{"identifier":"ENG-123","title":"Fix login","url":"https://linear.app/acme/issue/ENG-123/fix-login","description":"Body","state":{"name":"In Progress"},"team":{"key":"ENG"}}}}`))
	}))
	defer server.Close()
	issue, err := newLinearTestProvider(server).GetIssue(t.Context(), linearTestCredential(server.URL), server.URL+"/acme/issue/ENG-123/fix-login")
	if err != nil || issue.Key != "ENG-123" || issue.Title != "Fix login" || issue.State != "In Progress" || issue.Repository != "ENG" || issue.Description != "Body" {
		t.Fatalf("GetIssue() = %#v, %v", issue, err)
	}
	if issue.ConnectorID != "linear" || issue.Provider != trackerconnector.ProviderLinear || issue.WebURL != "https://linear.app/acme/issue/ENG-123/fix-login" {
		t.Fatalf("mapped identity = %#v", issue)
	}
	if method != http.MethodPost || path != "/graphql" || authorization != "lin_api_key" || contentType != "application/json" {
		t.Fatalf("request = %s %s auth=%q content-type=%q", method, path, authorization, contentType)
	}
	if body.Query != trackerconnector.LinearIssueQuery || body.Variables["key"] != "ENG-123" {
		t.Fatalf("body = %#v", body)
	}
}

func TestLinearGetIssueFallbacks(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte(`{"data":{"issue":{"identifier":"ENG-7","title":"T","url":"http://insecure.example/x","description":"","state":null,"team":null}}}`))
	}))
	defer server.Close()
	issue, err := newLinearTestProvider(server).GetIssue(t.Context(), linearTestCredential(server.URL), server.URL+"/acme/issue/ENG-7")
	if err != nil || issue.WebURL != server.URL+"/acme/issue/ENG-7" || issue.Repository != "acme" || issue.State != "" {
		t.Fatalf("fallback = %#v, %v", issue, err)
	}
}

func TestLinearGetIssueErrors(t *testing.T) {
	oversizedTitle := fmt.Sprintf(`{"data":{"issue":{"identifier":"ENG-1","title":%q}}}`, strings.Repeat("a", trackerconnector.IssueTitleLimit+1))
	oversizedDescription := fmt.Sprintf(`{"data":{"issue":{"identifier":"ENG-1","title":"T","description":%q}}}`, strings.Repeat("a", trackerconnector.IssueDescriptionLimit+1))
	tests := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"unauthorized", http.StatusUnauthorized, "", trackerconnector.ErrRemoteUnauthorized},
		{"forbidden", http.StatusForbidden, "", trackerconnector.ErrRemoteUnauthorized},
		{"server error", http.StatusInternalServerError, "", trackerconnector.ErrRemoteUnavailable},
		{"invalid json", http.StatusOK, "not-json", trackerconnector.ErrRemoteUnavailable},
		{"graphql errors", http.StatusOK, `{"errors":[{"message":"boom"}]}`, trackerconnector.ErrRemoteUnavailable},
		{"missing issue", http.StatusOK, `{"data":{"issue":null}}`, trackerconnector.ErrRemoteIssueNotFound},
		{"identifier mismatch", http.StatusOK, `{"data":{"issue":{"identifier":"OPS-1","title":"T"}}}`, trackerconnector.ErrRemoteUnavailable},
		{"invalid identifier", http.StatusOK, `{"data":{"issue":{"identifier":"eng-1","title":"T"}}}`, trackerconnector.ErrRemoteUnavailable},
		{"empty title", http.StatusOK, `{"data":{"issue":{"identifier":"ENG-1","title":" "}}}`, trackerconnector.ErrRemoteUnavailable},
		{"oversized title", http.StatusOK, oversizedTitle, trackerconnector.ErrRemoteUnavailable},
		{"oversized description", http.StatusOK, oversizedDescription, trackerconnector.ErrRemoteUnavailable},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				writer.WriteHeader(test.status)
				_, _ = io.WriteString(writer, test.body)
			}))
			defer server.Close()
			_, err := newLinearTestProvider(server).GetIssue(t.Context(), linearTestCredential(server.URL), server.URL+"/acme/issue/ENG-1")
			if !errors.Is(err, test.want) {
				t.Fatalf("GetIssue() error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestLinearGetIssueRejectsOversizedResponse(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(writer, strings.Repeat("x", trackerconnector.RemoteResponseLimit+1))
	}))
	defer server.Close()
	_, err := newLinearTestProvider(server).GetIssue(t.Context(), linearTestCredential(server.URL), server.URL+"/acme/issue/ENG-1")
	if !errors.Is(err, trackerconnector.ErrRemoteUnavailable) {
		t.Fatalf("GetIssue() error = %v", err)
	}
}

func TestLinearGetIssueRejectsInvalidCredentialsAndURLs(t *testing.T) {
	provider := trackerconnector.NewLinearProvider(failingHTTPClient{})
	credential := linearTestCredential("https://linear.app")
	if _, err := provider.GetIssue(t.Context(), trackerconnector.ResolvedCredential{Selection: credential.Selection}, "https://linear.app/acme/issue/ENG-1"); !errors.Is(err, trackerconnector.ErrSecretUnavailable) {
		t.Fatalf("missing secret error = %v", err)
	}
	broken := credential
	broken.BaseURL = ""
	if _, err := provider.GetIssue(t.Context(), broken, "https://linear.app/acme/issue/ENG-1"); !errors.Is(err, trackerconnector.ErrInvalid) {
		t.Fatalf("missing base URL error = %v", err)
	}
	httpAPI := credential
	httpAPI.APIBaseURL = "http://127.0.0.1/graphql"
	if _, err := provider.GetIssue(t.Context(), httpAPI, "https://linear.app/acme/issue/ENG-1"); !errors.Is(err, trackerconnector.ErrInvalid) {
		t.Fatalf("http API error = %v", err)
	}
	if _, err := provider.GetIssue(t.Context(), credential, "https://evil.example/acme/issue/ENG-1"); !errors.Is(err, trackerconnector.ErrInvalid) {
		t.Fatalf("evil host error = %v", err)
	}
}

func TestLinearGetIssueMapsTransportFailure(t *testing.T) {
	provider := trackerconnector.NewLinearProvider(failingHTTPClient{})
	_, err := provider.GetIssue(t.Context(), linearTestCredential("https://linear.app"), "https://linear.app/acme/issue/ENG-1")
	if !errors.Is(err, trackerconnector.ErrRemoteUnavailable) {
		t.Fatalf("GetIssue() error = %v", err)
	}
}

// failingHTTPClient 模拟网络不可达；不能用于任何真实请求。
type failingHTTPClient struct{}

func (failingHTTPClient) Do(*http.Request) (*http.Response, error) {
	return nil, errors.New("transport unavailable")
}

func newLinearTestProvider(server *httptest.Server) *trackerconnector.LinearProvider {
	return trackerconnector.NewLinearProvider(server.Client())
}

func linearTestCredential(baseURL string) trackerconnector.ResolvedCredential {
	return trackerconnector.ResolvedCredential{
		Selection: trackerconnector.Selection{ConnectorID: "linear", Provider: trackerconnector.ProviderLinear, BaseURL: baseURL, APIBaseURL: strings.TrimRight(baseURL, "/") + "/graphql"},
		Secret:    "lin_api_key",
	}
}
