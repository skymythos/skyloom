package openapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

const petDocument = `openapi: 3.0.3
security: [{token: []}]
components:
  securitySchemes:
    token: {type: http, scheme: bearer}
  parameters:
    id: {name: id, in: path, required: true, schema: {type: string}}
  schemas:
    Pet:
      type: object
      required: [name]
      additionalProperties: false
      properties:
        name: {type: string, minLength: 1}
        nickname: {type: string, nullable: true}
        child: {$ref: '#/components/schemas/Pet'}
paths:
  /pets/{id}:
    parameters: [{$ref: '#/components/parameters/id'}]
    put:
      operationId: updatePet
      summary: Update pet
      parameters:
        - {name: tags, in: query, schema: {type: array, items: {type: string}}}
        - {name: filter, in: query, style: deepObject, explode: true, schema: {type: object, properties: {color: {type: string}}}}
        - {name: x-trace, in: header, schema: {type: array, items: {type: string}}}
      requestBody:
        required: true
        content:
          application/json:
            schema: {$ref: '#/components/schemas/Pet'}
      responses: {'200': {description: OK}}
`

func compileTest(t *testing.T, source api.Source) *Engine {
	t.Helper()
	engine, err := Compile(source)
	if err != nil {
		t.Fatal(err)
	}
	return engine
}

// 真实 HTTP 验证模型参数的编码与可信认证注入分离，递归 local ref 保留校验。
func TestCallRealHTTP(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PUT" || r.URL.EscapedPath() != "/v1/pets/a%2Fb%20%E7%8C%AB" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.EscapedPath())
		}
		if got := r.URL.Query()["tags"]; len(got) != 2 || got[0] != "a,b" || got[1] != "two words" {
			t.Errorf("tags=%v", got)
		}
		if r.URL.Query().Get("filter[color]") != "red&blue" {
			t.Errorf("query=%s", r.URL.RawQuery)
		}
		if r.Header.Get("Authorization") != "Bearer runtime" || r.Header.Get("X-Trace") != "one,two" || r.Header.Get("X-Static") != "yes" {
			t.Errorf("headers=%v", r.Header)
		}
		if r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("content type=%s", r.Header.Get("Content-Type"))
		}
		data, _ := io.ReadAll(r.Body)
		if string(data) != `{"child":{"name":"child"},"name":"cat","nickname":null}` {
			t.Errorf("body=%s", data)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":9007199254740993}`)
	}))
	defer server.Close()
	engine := compileTest(t, api.Source{URL: server.URL + "/v1", Document: petDocument, Auth: api.Authentication{Type: "header"}, Headers: map[string]string{"Authorization": "Bearer static", "X-Static": "yes"}})
	args := json.RawMessage(`{"path":{"id":"a/b 猫"},"query":{"tags":["a,b","two words"],"filter":{"color":"red&blue"}},"headers":{"x-trace":["one","two"]},"body":{"name":"cat","nickname":null,"child":{"name":"child"}}}`)
	result, err := engine.Call(context.Background(), server.Client(), map[string]string{"authorization": "Bearer runtime"}, "updatePet", args)
	if err != nil || result.IsError {
		t.Fatalf("result=%v err=%v", result, err)
	}
	data, _ := json.Marshal(result.StructuredContent)
	if string(data) != `{"body":{"id":9007199254740993},"status":200}` {
		t.Fatalf("structured=%s", data)
	}
	if len(result.Content) != 1 {
		t.Fatalf("content=%v", result.Content)
	}
}

func TestInputValidationBeforeHTTP(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("invalid arguments reached upstream") }))
	defer server.Close()
	engine := compileTest(t, api.Source{URL: server.URL, Document: petDocument, Auth: api.Authentication{Type: "header"}})
	cases := []string{``, `null`, `[]`, `invalid`, `{} {}`, `{}`, `{"path":{"id":3},"body":{"name":"cat"}}`, `{"path":{"id":"1"},"body":{"name":""}}`, `{"path":{"id":"1"},"body":{"name":"cat","child":{"name":4}}}`, `{"path":{"id":"1"},"body":{"name":"cat"},"headers":{"Authorization":"evil"}}`}
	for _, input := range cases {
		t.Run(input, func(t *testing.T) {
			_, err := engine.Call(context.Background(), server.Client(), nil, "updatePet", json.RawMessage(input))
			if err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
	if _, err := engine.Call(context.Background(), server.Client(), nil, "missing", nil); err == nil {
		t.Fatal("unknown tool accepted")
	}
	if _, err := engine.Call(context.Background(), nil, nil, "updatePet", nil); err == nil {
		t.Fatal("nil client accepted")
	}
}

func minimalDocument(operation map[string]any) string {
	data, _ := json.Marshal(map[string]any{"openapi": "3.1.0", "paths": map[string]any{"/items": map[string]any{"get": operation}}})
	return string(data)
}

func TestHTTPResults(t *testing.T) {
	cases := []struct {
		status    int
		body      string
		wantError bool
	}{
		{200, `{"ok":true}`, false}, {204, "", false}, {200, "", false}, {404, "missing", true}, {503, `[1,2]`, true}, {200, "null", false},
	}
	for _, tc := range cases {
		t.Run(http.StatusText(tc.status)+tc.body, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			engine := compileTest(t, api.Source{URL: server.URL, Document: minimalDocument(map[string]any{})})
			result, err := engine.Call(context.Background(), server.Client(), nil, "get_items", nil)
			if err != nil {
				t.Fatal(err)
			}
			if result.IsError != tc.wantError {
				t.Fatalf("IsError=%v", result.IsError)
			}
			if object(result.StructuredContent)["status"] != tc.status {
				t.Errorf("structured=%v", result.StructuredContent)
			}
		})
	}
}

func TestResponseLimitAndNetworkFailure(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = io.WriteString(w, strings.Repeat("x", maxResponseBytes+1))
	}))
	engine := compileTest(t, api.Source{URL: server.URL, Document: minimalDocument(map[string]any{})})
	if _, err := engine.Call(context.Background(), server.Client(), nil, "get_items", nil); err == nil {
		t.Fatal("oversized response accepted")
	}
	if calls != 1 {
		t.Fatalf("calls=%d", calls)
	}
	server.Close()
	if _, err := engine.Call(context.Background(), server.Client(), nil, "get_items", nil); err == nil {
		t.Fatal("network failure accepted")
	}
}

func TestToolsAreIndependent(t *testing.T) {
	engine := compileTest(t, api.Source{URL: "https://api.example.com", Document: minimalDocument(map[string]any{})})
	first := engine.Tools()
	first[0].Name = "changed"
	object(first[0].InputSchema)["properties"] = nil
	second := engine.Tools()
	if second[0].Name != "get_items" || object(second[0].InputSchema)["properties"] == nil {
		t.Fatal("tools exposed internal mutable state")
	}
}
