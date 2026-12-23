package application

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"gopkg.in/yaml.v3"
)

func selfOpenAPIDocument(t *testing.T) string {
	t.Helper()
	path := filepath.Join("..", "..", "..", "..", "..", "api", "openapi", "bundle", "openapi.yaml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	paths := doc["paths"].(map[string]any)
	selected := map[string]any{}
	for _, name := range []string{"/healthz", "/api/v1/auth/me", "/api/v1/workspace/list"} {
		if paths[name] == nil {
			t.Fatalf("real OpenAPI contract is missing %s", name)
		}
		selected[name] = paths[name]
	}
	doc["paths"] = selected
	components := doc["components"].(map[string]any)
	kept := map[string]any{"securitySchemes": components["securitySchemes"]}
	selfOpenAPIReferences(t, selected, components, kept)
	doc["components"] = kept
	raw, err = json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func selfOpenAPIReferences(t *testing.T, value any, components, kept map[string]any) {
	t.Helper()
	switch value := value.(type) {
	case map[string]any:
		selfOpenAPIRef(t, value, components, kept)
		for _, child := range value {
			selfOpenAPIReferences(t, child, components, kept)
		}
	case []any:
		for _, child := range value {
			selfOpenAPIReferences(t, child, components, kept)
		}
	}
}

func selfOpenAPIRef(t *testing.T, value, components, kept map[string]any) {
	t.Helper()
	ref, ok := value["$ref"].(string)
	if !ok {
		return
	}
	parts := strings.Split(ref, "/")
	if len(parts) < 4 || parts[0] != "#" || parts[1] != "components" {
		t.Fatalf("unsupported reference in Fusion contract projection: %s", ref)
	}
	kind := parts[2]
	name := strings.ReplaceAll(strings.ReplaceAll(parts[3], "~1", "/"), "~0", "~")
	destination, ok := kept[kind].(map[string]any)
	if !ok {
		destination = map[string]any{}
		kept[kind] = destination
	}
	if _, exists := destination[name]; exists {
		return
	}
	original := components[kind].(map[string]any)[name]
	if original == nil {
		t.Fatalf("unresolved Fusion contract reference: %s", ref)
	}
	destination[name] = original
	selfOpenAPIReferences(t, original, components, kept)
}

func selfOpenAPIHTTP(t *testing.T, baseURL, path, method, body, cookie string, status int) ([]byte, []*http.Cookie) {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), method, baseURL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Cookie", cookie)
	request.Header.Set("Origin", baseURL)
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()
	raw, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != status {
		t.Fatalf("%s %s: status=%d want=%d err=%v", method, path, response.StatusCode, status, err)
	}
	return raw, response.Cookies()
}

type selfOpenAPITransport struct{ headers map[string]string }

func (transport selfOpenAPITransport) RoundTrip(request *http.Request) (*http.Response, error) {
	copy := request.Clone(request.Context())
	copy.Header = request.Header.Clone()
	for name, value := range transport.headers {
		copy.Header.Set(name, value)
	}
	return http.DefaultTransport.RoundTrip(copy)
}

func selfOpenAPISession(t *testing.T, prepared api.Prepared) *mcp.ClientSession {
	t.Helper()
	client := &http.Client{Timeout: 20 * time.Second, Transport: selfOpenAPITransport{prepared.Headers}}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "fusion-self-openapi-test", Version: "1"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: prepared.URL, HTTPClient: client, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

type selfOpenAPIEnvelope struct {
	Code  string          `json:"code"`
	Data  json.RawMessage `json:"data"`
	Total int             `json:"total"`
}

func selfOpenAPICall(t *testing.T, session *mcp.ClientSession, name string, arguments any, status int, code string) selfOpenAPIEnvelope {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: arguments})
	if err != nil {
		t.Fatal(name, err)
	}
	if result.IsError != (status >= 400) || len(result.Content) != 1 {
		t.Fatalf("%s: wrong MCP error/content state", name)
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatal("missing HTTP result text")
	}
	var value struct {
		Status int             `json:"status"`
		Body   json.RawMessage `json:"body"`
	}
	if json.Unmarshal([]byte(text.Text), &value) != nil || value.Status != status {
		t.Fatalf("%s: wrong upstream HTTP status, want %d", name, status)
	}
	var envelope selfOpenAPIEnvelope
	if code == "" {
		var message string
		if json.Unmarshal(value.Body, &message) != nil || strings.TrimSpace(message) != "unauthorized" {
			t.Fatal("upstream authentication failure was not preserved")
		}
		return envelope
	}
	if json.Unmarshal(value.Body, &envelope) != nil || envelope.Code != code {
		t.Fatalf("%s: wrong Fusion business response, want %s", name, code)
	}
	return envelope
}
