package gateway

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	valuebinding "github.com/SkyMythos-ai/fusion-harness/contracts/valuebinding/v1"
)

func TestOpenAPIToolsReadsSavedDocumentWithoutConnectionOrCredentials(t *testing.T) {
	s, server, calls := fixture(t)
	s.config.Store = failingStore{err: errors.New("declarations must not access storage")}
	s.config.Client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("saved document must not request an upstream")
		return nil, nil
	})}
	for _, auth := range []string{"none", "header", "query", "oauth"} {
		t.Run(auth, func(t *testing.T) {
			source := api.Source{Type: "openapi", URL: "http://api.test/base", Document: previewDocument, Auth: api.Authentication{Type: auth}}
			source.ParameterBindings = &api.ParameterBindings{Headers: map[string]valuebinding.Value{"X-Key": {Kind: "envRef", Key: "MCP_API_KEY"}}}
			if auth == "oauth" {
				source.Auth.OAuth = &api.OAuthConfig{ClientID: "{{artifact.CLIENT_ID}}", ClientSecret: "{{artifact.CLIENT_SECRET}}"}
			}
			raw, _ := json.Marshal(api.PreviewRequest{Source: source})
			body := post(t, server.URL+"/v1/openapi-tools", string(raw), "Bearer "+s.config.ManagementToken, 200)
			var result api.Preview
			if json.Unmarshal(body, &result) != nil || len(result.Tools) != 1 || result.Tools[0].Name != "hello" || result.Source != nil || calls.Load() != 0 {
				t.Fatalf("invalid declarations: %s", body)
			}
			if strings.Contains(string(body), "CLIENT_SECRET") || strings.Contains(string(body), "MCP_API_KEY") {
				t.Fatal("declarations exposed connection parameters")
			}
		})
	}
	post(t, server.URL+"/v1/openapi-tools", `{}`, "", 403)
}

func TestOpenAPIToolsExcludesUnresolvedQueryCredentialAndRespectsSelection(t *testing.T) {
	s, _, _ := fixture(t)
	document := strings.Replace(previewDocument, `"operationId":"hello"`, `"operationId":"hello","parameters":[{"name":"api_key","in":"query","required":true,"schema":{"type":"string"}},{"name":"city","in":"query","schema":{"type":"string"}}]`, 1)
	source := api.Source{Type: "openapi", URL: "http://api.test", Document: document, Auth: api.Authentication{Type: "query"}, ParameterBindings: &api.ParameterBindings{Query: map[string]valuebinding.Value{"api_key": {Kind: "envRef", Key: "MCP_API_KEY"}}}}
	result, err := s.OpenAPITools(t.Context(), api.PreviewRequest{Source: source})
	if err != nil || len(result.Tools) != 1 {
		t.Fatalf("declarations=%+v err=%v", result, err)
	}
	var schema map[string]any
	if json.Unmarshal(result.Tools[0].InputSchema, &schema) != nil {
		t.Fatal("invalid input schema")
	}
	properties := schema["properties"].(map[string]any)["query"].(map[string]any)["properties"].(map[string]any)
	if properties["api_key"] != nil || properties["city"] == nil || source.Query != nil {
		t.Fatal("credential entered model parameters or source was mutated", schema)
	}
	source.AllowedTools = []string{}
	result, err = s.OpenAPITools(t.Context(), api.PreviewRequest{Source: source})
	if err != nil || result.Tools == nil || len(result.Tools) != 0 {
		t.Fatal("explicit empty tool selection was ignored", result, err)
	}
}

func TestOpenAPIToolsLegacyDocumentURLFetchesOnlyDocument(t *testing.T) {
	s, _, _ := fixture(t)
	requests := 0
	s.config.Client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.Method != http.MethodGet || r.URL.Path != "/spec.json" || r.Header.Get("Authorization") != "" || r.URL.Query().Get("api_key") != "" {
			t.Fatal("document request executed an API or forwarded credentials")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(previewDocument)), Header: http.Header{}}, nil
	})}
	source := api.Source{Type: "openapi", DocumentURL: "http://spec.test/spec.json", Auth: api.Authentication{Type: "oauth"}, Headers: map[string]string{"Authorization": "Bearer private-key"}}
	result, err := s.OpenAPITools(t.Context(), api.PreviewRequest{Source: source})
	if err != nil || len(result.Tools) != 1 || requests != 1 || result.Source != nil {
		t.Fatalf("declarations=%+v err=%v requests=%d", result, err, requests)
	}
}

func TestOpenAPIToolsRejectsOtherSourcesAndInvalidDocuments(t *testing.T) {
	s, _, _ := fixture(t)
	for _, source := range []api.Source{
		binding().Source,
		{Type: "local_mcp", Command: "npx"},
		{Type: "openapi", URL: "http://api.test", Document: "broken"},
		{Type: "openapi", URL: "http://api.test", Document: previewDocument, DocumentURL: "http://spec.test/spec.json"},
		{Type: "openapi", URL: "http://api.test", Document: previewDocument, Transport: "sse"},
	} {
		if _, err := s.OpenAPITools(t.Context(), api.PreviewRequest{Source: source}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("accepted invalid declarations source: %+v err=%v", source, err)
		}
	}
}
