package openapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func serializationDocument(location, style string, explode bool, schema any) string {
	path := "/items"
	if location == "path" {
		path += "/{value}"
	}
	parameter := map[string]any{"name": "value", "in": location, "style": style, "explode": explode, "schema": schema}
	if location == "path" {
		parameter["required"] = true
	}
	data, _ := json.Marshal(map[string]any{"openapi": "3.1.0", "paths": map[string]any{path: map[string]any{"get": map[string]any{"operationId": "check", "parameters": []any{parameter}}}}})
	return string(data)
}

func TestSerializationStylesRealHTTP(t *testing.T) {
	array := map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	obj := map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "string"}, "b": map[string]any{"type": "string"}}}
	cases := []struct {
		location, style    string
		explode            bool
		schema             any
		input, path, query string
	}{
		{"path", "simple", false, array, `["a/b","x,y"]`, "/items/a%2Fb,x%2Cy", ""},
		{"path", "simple", true, obj, `{"b":"x,y","a":"a/b"}`, "/items/a=a%2Fb,b=x%2Cy", ""},
		{"path", "simple", false, obj, `{"b":"x,y","a":"a/b"}`, "/items/a,a%2Fb,b,x%2Cy", ""},
		{"path", "simple", false, map[string]any{"type": "string"}, `".."`, "/items/%2E%2E", ""},
		{"query", "form", false, array, `["a,b","two words"]`, "/items", "value=a%2Cb%2Ctwo+words"},
		{"query", "form", true, obj, `{"b":"two words","a":"a,b"}`, "/items", "a=a%2Cb&b=two+words"},
		{"query", "form", false, obj, `{"b":"two words","a":"a,b"}`, "/items", "value=a%2Ca%2Cb%2Cb%2Ctwo+words"},
		{"query", "form", true, map[string]any{"type": "boolean"}, `false`, "/items", "value=false"},
	}
	for _, tc := range cases {
		t.Run(tc.location+tc.style+tc.input, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.EscapedPath() != tc.path || r.URL.RawQuery != tc.query {
					t.Errorf("got %s?%s want %s?%s", r.URL.EscapedPath(), r.URL.RawQuery, tc.path, tc.query)
				}
				w.WriteHeader(204)
			}))
			defer server.Close()
			engine := compileTest(t, api.Source{URL: server.URL, Document: serializationDocument(tc.location, tc.style, tc.explode, tc.schema)})
			args := json.RawMessage(`{"` + tc.location + `":{"value":` + tc.input + `}}`)
			if _, err := engine.Call(context.Background(), server.Client(), nil, "check", args); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestInjectedHeaderFailures(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unsafe headers reached upstream") }))
	defer server.Close()
	engine := compileTest(t, api.Source{URL: server.URL, Document: minimalDocument(map[string]any{})})
	for _, headers := range []map[string]string{{"Host": "elsewhere"}, {"Proxy-Authorization": "secret"}, {"X-Trace": "bad\r\ninjection"}} {
		if _, err := engine.Call(context.Background(), server.Client(), headers, "get_items", nil); err == nil {
			t.Fatal("unsafe injected headers accepted")
		}
	}
	engine = compileTest(t, api.Source{URL: server.URL, Document: minimalDocument(map[string]any{}), Headers: map[string]string{"Connection": "close"}})
	if _, err := engine.Call(context.Background(), server.Client(), nil, "get_items", nil); err == nil {
		t.Fatal("unsafe source header accepted")
	}
}

func TestAuthenticationHeaderCannotBeModelParameter(t *testing.T) {
	doc := parameterDocument(map[string]any{"name": "X-Key", "in": "header", "schema": map[string]any{"type": "string"}})
	var parsed map[string]any
	_ = json.Unmarshal([]byte(doc), &parsed)
	parsed["components"] = map[string]any{"securitySchemes": map[string]any{"key": map[string]any{"type": "apiKey", "in": "header", "name": "x-key"}}}
	data, _ := json.Marshal(parsed)
	if _, err := Compile(api.Source{URL: "https://api.example", Document: string(data)}); err == nil {
		t.Fatal("model authentication header accepted")
	}
}

func TestParameterOverrideAndArrayReference(t *testing.T) {
	doc := `{"openapi":"3.1.0","paths":{"/items":{"parameters":[{"name":"q","in":"query","required":true,"schema":{"type":"string"}}],"get":{"operationId":"override","parameters":[{"name":"q","in":"query","required":true,"schema":{"type":"integer"}}]},"put":{"operationId":"reference","parameters":[{"$ref":"#/paths/~1items/get/parameters/0"}]}}}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != "9007199254740993" {
			t.Errorf("number=%s", r.URL.Query().Get("q"))
		}
		w.WriteHeader(204)
	}))
	defer server.Close()
	engine := compileTest(t, api.Source{URL: server.URL, Document: doc})
	for _, name := range []string{"override", "reference"} {
		if _, err := engine.Call(context.Background(), server.Client(), nil, name, json.RawMessage(`{"query":{"q":9007199254740993}}`)); err != nil {
			t.Fatal(err)
		}
		if _, err := engine.Call(context.Background(), server.Client(), nil, name, json.RawMessage(`{"query":{"q":"wrong"}}`)); err == nil {
			t.Fatal("parameter override ignored")
		}
	}
}

func TestRequestCancellationAndNoWriteRetry(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(503) }))
	defer server.Close()
	doc := strings.Replace(minimalDocument(map[string]any{"operationId": "write"}), `"get":`, `"post":`, 1)
	engine := compileTest(t, api.Source{URL: server.URL, Document: doc})
	result, err := engine.Call(context.Background(), server.Client(), nil, "write", nil)
	if err != nil || !result.IsError || calls != 1 {
		t.Fatalf("result=%v err=%v calls=%d", result, err, calls)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := engine.Call(ctx, server.Client(), nil, "write", nil); err == nil {
		t.Fatal("cancelled call accepted")
	}
	if calls != 1 {
		t.Fatal("cancelled call reached upstream")
	}
}
