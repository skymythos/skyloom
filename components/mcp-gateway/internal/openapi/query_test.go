package openapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

const queryAuthDocument = `openapi: 3.1.0
security: [{key: []}]
components:
  securitySchemes:
    key: {type: apiKey, in: query, name: access_key}
paths:
  /items:
    get:
      operationId: listItems
      parameters:
        - {name: q, in: query, required: true, schema: {type: string}}
        - {name: tenant, in: query, schema: {type: string}}
      responses: {'200': {description: OK}}
`

// TestQueryAuthenticationInjectsRealRequestAndKeepsBusinessParameters 验证凭据进入实际 HTTP
// 请求、原有业务参数保留，且同名工具输入不能覆盖凭据。
func TestQueryAuthenticationInjectsRealRequestAndKeepsBusinessParameters(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		values := r.URL.Query()
		if values.Get("access_key") != "personal-secret" {
			t.Errorf("authentication query missing: %s", r.URL.RawQuery)
		}
		if values.Get("q") != "a b" || len(values["tenant"]) != 1 || values.Get("tenant") != "owner" {
			t.Errorf("business query changed: %s", r.URL.RawQuery)
		}
		if values.Get("units") != "metric" {
			t.Errorf("base URL query dropped: %s", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer server.Close()
	source := api.Source{
		Type: "openapi", URL: server.URL + "?units=metric", Document: queryAuthDocument,
		Auth:  api.Authentication{Type: "query"},
		Query: map[string]string{"access_key": "personal-secret", "tenant": "owner"},
	}
	engine, err := Compile(source)
	if err != nil {
		t.Fatal(err)
	}
	name := engine.Tools()[0].Name
	result, err := engine.Call(context.Background(), server.Client(), nil, name, json.RawMessage(`{"query":{"q":"a b"}}`))
	if err != nil || result == nil {
		t.Fatalf("call=%v err=%v", result, err)
	}
	if _, err := engine.Call(context.Background(), server.Client(), nil, name, json.RawMessage(`{"query":{"q":"a b","tenant":"attacker"}}`)); err == nil {
		t.Fatal("configured query credential accepted as model input")
	}
	if requests.Load() != 1 {
		t.Fatalf("requests=%d", requests.Load())
	}
}

// TestQueryAuthenticationParameterIsNotModelInput 验证 OpenAPI apiKey query 参数不再进入工具 Schema。
func TestQueryAuthenticationParameterIsNotModelInput(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	engine, err := Compile(api.Source{
		Type: "openapi", URL: server.URL, Document: queryAuthDocument,
		Auth:  api.Authentication{Type: "query"},
		Query: map[string]string{"access_key": "personal-secret"},
	})
	if err != nil {
		t.Fatal(err)
	}
	tool := engine.Tools()[0]
	raw, err := json.Marshal(tool.InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "access_key") {
		t.Fatalf("authentication query leaked into tool schema: %s", raw)
	}
	if !strings.Contains(string(raw), `"q"`) {
		t.Fatalf("business query removed from tool schema: %s", raw)
	}
	if _, err := engine.Call(context.Background(), server.Client(), nil, tool.Name, json.RawMessage(`{"query":{"q":"x","access_key":"attacker"}}`)); err == nil {
		t.Fatal("model-supplied authentication query accepted")
	}
}

// TestQueryAuthenticationDoesNotLeakIntoErrors 验证请求失败时错误文本不回显查询凭据。
func TestQueryAuthenticationDoesNotLeakIntoErrors(t *testing.T) {
	client := &http.Client{Transport: roundTripError(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("upstream connection refused")
	})}
	engine, err := Compile(api.Source{
		Type: "openapi", URL: "https://api.example.test", Document: queryAuthDocument,
		Auth:  api.Authentication{Type: "query"},
		Query: map[string]string{"access_key": "personal-secret"},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = engine.Call(context.Background(), client, nil, engine.Tools()[0].Name, json.RawMessage(`{"query":{"q":"x"}}`))
	if err == nil || strings.Contains(err.Error(), "personal-secret") {
		t.Fatalf("unsafe error: %v", err)
	}
}

func TestConfiguredQueryCredentialDoesNotRequireSecurityScheme(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("access_key") != "personal+key&=中文" || r.URL.Query().Get("city") != "London" {
			t.Error("configured credential or business input missing")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer server.Close()
	document := `openapi: 3.1.0
paths:
  /weather:
    get:
      operationId: weather
      parameters:
        - {name: access_key, in: query, required: true, schema: {type: string}}
        - {name: city, in: query, required: true, schema: {type: string}}
      responses: {'200': {description: OK}}
`
	engine, err := Compile(api.Source{Type: "openapi", URL: server.URL, Document: document, Auth: api.Authentication{Type: "query"}, Query: map[string]string{"access_key": "personal+key&=中文"}})
	if err != nil {
		t.Fatal(err)
	}
	tool := engine.Tools()[0]
	schema, err := json.Marshal(tool.InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(schema), "access_key") {
		t.Fatal("configured credential remains a required model input")
	}
	if _, err := engine.Call(context.Background(), server.Client(), nil, tool.Name, json.RawMessage(`{"query":{"city":"London"}}`)); err != nil {
		t.Fatal(err)
	}
}

type roundTripError func(*http.Request) (*http.Response, error)

func (f roundTripError) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }
