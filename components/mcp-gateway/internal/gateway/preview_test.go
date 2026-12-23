package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

const previewDocument = `{"openapi":"3.1.0","info":{"title":"test","version":"1"},"servers":[{"url":"/api"}],"paths":{"/hello":{"get":{"operationId":"hello","responses":{"200":{"description":"ok"}}}}}}`

func TestPreviewRemoteIsStatelessAndNeverExecutes(t *testing.T) {
	s, server, calls := fixture(t)
	s.config.Store = failingStore{err: errors.New("preview must not access storage")}
	for _, auth := range []string{"none", "header"} {
		source := binding().Source
		if auth == "none" {
			source.Auth.Type, source.URL, source.Headers = "none", "http://upstream.test/public", nil
		}
		raw, _ := json.Marshal(api.PreviewRequest{Source: source})
		body := post(t, server.URL+"/v1/preview", string(raw), "Bearer "+s.config.ManagementToken, 200)
		var result api.Preview
		if json.Unmarshal(body, &result) != nil || len(result.Tools) != 1 || result.Source != nil {
			t.Fatalf("invalid preview: %s", body)
		}
		if result.Tools[0].Execution.ToolName != "read" || strings.Contains(string(body), "personal-secret") || calls.Load() != 0 {
			t.Fatal("preview executed a tool or exposed credentials")
		}
	}
	post(t, server.URL+"/v1/preview", `{}`, "", 403)
}

func TestPreviewFreezesOpenAPIWithoutCredentialEcho(t *testing.T) {
	s, _, _ := fixture(t)
	requests := 0
	s.config.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.Path != "/spec.json" || r.Header.Get("Authorization") != "" {
			t.Fatal("document fetch executed an operation or forwarded API credentials")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(previewDocument)), Header: http.Header{}}, nil
	})}
	q := api.PreviewRequest{Source: api.Source{Type: "openapi", DocumentURL: "http://spec.test/spec.json", Auth: api.Authentication{Type: "header"}, Headers: map[string]string{"Authorization": "Bearer secret"}}}
	result, err := s.Preview(t.Context(), q)
	if err != nil || requests != 1 || result.Source == nil || result.Source.URL != "http://spec.test/api" || result.Source.Document != previewDocument {
		t.Fatalf("preview=%+v err=%v requests=%d", result, err, requests)
	}
	execution := result.Tools[0].Execution
	if execution.Method != "GET" || execution.Path != "/hello" || execution.BaseURL != "http://spec.test/api" {
		t.Fatalf("execution=%+v", execution)
	}
	raw, _ := json.Marshal(result)
	if strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "headers") {
		t.Fatal("preview exposed credentials")
	}
}

func TestPreviewRejectsUnsupportedSourcesAndInvalidDeclarations(t *testing.T) {
	s, _, _ := fixture(t)
	for _, source := range []api.Source{
		{Type: "local_mcp", Auth: api.Authentication{Type: "none"}},
		{Type: "remote_mcp", URL: "http://upstream.test/public", Command: "npx", Auth: api.Authentication{Type: "none"}},
		{Type: "remote_mcp", URL: "http://upstream.test/public", Auth: api.Authentication{Type: "oauth"}},
		{Type: "remote_mcp", URL: "http://169.254.169.254/mcp", Auth: api.Authentication{Type: "none"}},
		{Type: "openapi", URL: "http://api.test", Document: "broken", Auth: api.Authentication{Type: "none"}},
	} {
		if _, err := s.Preview(t.Context(), api.PreviewRequest{Source: source}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted invalid source %+v: %v", source, err)
		}
	}
	if _, err := declaredTools(binding().Source, nil); err != nil {
		t.Fatal("empty catalog should be valid", err)
	}
}
