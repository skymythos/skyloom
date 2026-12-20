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

func TestCompileRejectsUnsupportedDocuments(t *testing.T) {
	cases := []string{
		"", "[", "[]", "null", "openapi: 2.0", "openapi: 3.1.0\npaths: {}",
		`{"openapi":"3.1.0","paths":{"/x":{"$ref":"https://evil.example/spec.json#/paths/x"}}}`,
		`{"openapi":"3.1.0","paths":{"/x":{"$ref":"#/missing"}}}`,
		`{"openapi":"3.1.0","paths":{"/x":{"$ref":"#/paths/~1x"}}}`,
		`{"openapi":"3.1.0","paths":{"wrong":{"get":{}}}}`,
		`{"openapi":"3.1.0","paths":{"/x?evil":{"get":{}}}}`,
		`{"openapi":"3.1.0","paths":{"/x":{"get":3}}}`,
		`{"openapi":"3.1.0","paths":{"/x/{id}":{"get":{}}}}`,
		minimalDocument(map[string]any{"requestBody": map[string]any{"content": map[string]any{"text/plain": map[string]any{}}}}),
		minimalDocument(map[string]any{"requestBody": map[string]any{"content": map[string]any{"application/json": map[string]any{}}}}),
		minimalDocument(map[string]any{"requestBody": 3}),
		minimalDocument(map[string]any{"parameters": []any{3}}),
	}
	for _, document := range cases {
		t.Run(document, func(t *testing.T) {
			if _, err := Compile(api.Source{URL: "https://api.example", Document: document}); err == nil {
				t.Fatal("unsupported document accepted")
			}
		})
	}
}

func parameterDocument(parameter map[string]any) string {
	return minimalDocument(map[string]any{"parameters": []any{parameter}})
}

func TestCompileRejectsUnsupportedParameters(t *testing.T) {
	cases := []map[string]any{
		{}, {"name": "q", "in": "query"},
		{"name": "q", "in": "cookie", "schema": map[string]any{"type": "string"}},
		{"name": "q", "in": "query", "schema": map[string]any{"type": "string"}, "style": "spaceDelimited"},
		{"name": "q", "in": "query", "schema": map[string]any{"type": "string"}, "allowReserved": true},
		{"name": "q", "in": "query", "schema": map[string]any{"type": "string"}, "content": map[string]any{}},
		{"name": "q", "in": "query", "schema": map[string]any{"type": "object"}, "style": "deepObject", "explode": false},
		{"name": "id", "in": "path", "schema": map[string]any{"type": "string"}},
		{"name": "id", "in": "path", "required": true, "schema": map[string]any{"type": "string"}},
		{"name": "q", "in": "query", "schema": map[string]any{"type": "wrong"}},
		{"name": "q", "in": "query", "schema": map[string]any{"$dynamicRef": "#foo"}},
		{"name": "q", "in": "query", "schema": map[string]any{"$id": "https://elsewhere.example"}},
	}
	for _, name := range []string{"Authorization", "Host", "Cookie", "Proxy-Whatever", "Connection", "TE", "Content-Length"} {
		cases = append(cases, map[string]any{"name": name, "in": "header", "schema": map[string]any{"type": "string"}})
	}
	for _, parameter := range cases {
		t.Run(str(parameter["name"])+str(parameter["style"]), func(t *testing.T) {
			if _, err := Compile(api.Source{URL: "https://api.example", Document: parameterDocument(parameter)}); err == nil {
				t.Fatal("unsupported parameter accepted")
			}
		})
	}
}

func TestCompileBaseURLAndNames(t *testing.T) {
	for _, base := range []string{"", "://bad", "ftp://api.example", "https://user:pass@api.example", "https://api.example?", "https://api.example#frag"} {
		if _, err := Compile(api.Source{URL: base, Document: minimalDocument(map[string]any{})}); err == nil {
			t.Errorf("base %q accepted", base)
		}
	}
	document := `{"openapi":"3.1.0","paths":{"/a":{"get":{"operationId":"same"},"put":{"operationId":"same"}},"/b":{"get":{"operationId":"***"}},"/c":{"post":{}}}}`
	engine := compileTest(t, api.Source{URL: "https://api.example", Document: document})
	names := []string{}
	for _, tool := range engine.Tools() {
		names = append(names, tool.Name)
	}
	if strings.Join(names, ",") != "operation,post_c,same,same_2" {
		t.Fatalf("names=%v", names)
	}
	long := strings.Repeat("x", 200)
	engine = compileTest(t, api.Source{URL: "https://api.example", Document: minimalDocument(map[string]any{"operationId": long})})
	if len(engine.Tools()[0].Name) != 110 {
		t.Fatal("long name was not bounded")
	}
}

func securityDocument(scheme map[string]any, requirements any) string {
	data, _ := json.Marshal(map[string]any{"openapi": "3.1.0", "security": requirements, "components": map[string]any{"securitySchemes": map[string]any{"auth": scheme}}, "paths": map[string]any{"/items": map[string]any{"get": map[string]any{}}}})
	return string(data)
}

func TestSecurityMatching(t *testing.T) {
	required := []any{map[string]any{"auth": []any{}}}
	cases := []struct {
		scheme map[string]any
		mode   string
		valid  bool
	}{
		{map[string]any{"type": "apiKey", "in": "header", "name": "X-Key"}, "header", true},
		{map[string]any{"type": "apiKey", "in": "cookie", "name": "fusion_session"}, "header", true},
		{map[string]any{"type": "apiKey", "in": "cookie", "name": "fusion_session"}, "none", false},
		{map[string]any{"type": "apiKey", "in": "cookie", "name": ""}, "header", false},
		{map[string]any{"type": "http", "scheme": "Bearer"}, "header", true},
		{map[string]any{"type": "oauth2"}, "oauth", true},
		{map[string]any{"type": "oauth2"}, "header", false},
		{map[string]any{"type": "http", "scheme": "bearer"}, "none", false},
		{map[string]any{"type": "apiKey", "in": "query", "name": "key"}, "query", true},
		{map[string]any{"type": "apiKey", "in": "query", "name": "key"}, "header", false},
		{map[string]any{"type": "apiKey", "in": "header", "name": "Host"}, "header", false},
		{map[string]any{"type": "http", "scheme": "basic"}, "header", false},
		{map[string]any{"type": "openIdConnect"}, "oauth", false},
	}
	for _, tc := range cases {
		t.Run(str(tc.scheme["type"])+tc.mode, func(t *testing.T) {
			_, err := Compile(api.Source{URL: "https://api.example", Document: securityDocument(tc.scheme, required), Auth: api.Authentication{Type: tc.mode}})
			if (err == nil) != tc.valid {
				t.Fatalf("err=%v valid=%v", err, tc.valid)
			}
		})
	}
}

func TestSecurityAlternativesAndOverride(t *testing.T) {
	scheme := map[string]any{"type": "oauth2"}
	for _, requirements := range []any{[]any{map[string]any{"auth": []any{}}, map[string]any{}}, []any{}, nil} {
		compileTest(t, api.Source{URL: "https://api.example", Document: securityDocument(scheme, requirements)})
	}
	for _, requirements := range []any{"wrong", []any{nil}, []any{map[string]any{"auth": []any{}, "another": []any{}}}, []any{map[string]any{"missing": []any{}}}} {
		if _, err := Compile(api.Source{URL: "https://api.example", Document: securityDocument(scheme, requirements)}); err == nil {
			t.Fatal("unsupported security accepted")
		}
	}
	for _, mode := range []string{"header", "oauth"} {
		compileTest(t, api.Source{URL: "https://api.example", Document: minimalDocument(map[string]any{}), Auth: api.Authentication{Type: mode}})
	}
	if _, err := Compile(api.Source{URL: "https://api.example", Document: minimalDocument(map[string]any{}), Auth: api.Authentication{Type: "unknown"}}); err == nil {
		t.Fatal("unknown auth accepted")
	}
	doc := securityDocument(scheme, []any{map[string]any{"auth": []any{}}})
	var parsed map[string]any
	_ = json.Unmarshal([]byte(doc), &parsed)
	object(object(object(parsed["paths"])["/items"])["get"])["security"] = []any{}
	data, _ := json.Marshal(parsed)
	compileTest(t, api.Source{URL: "https://api.example", Document: string(data)})
}

func TestNullableReferenceAndNumericBounds(t *testing.T) {
	doc := `{"openapi":"3.0.3","components":{"schemas":{"a/b":{"type":"integer","minimum":2,"exclusiveMinimum":true}}},"paths":{"/items":{"get":{"parameters":[{"name":"q","in":"query","schema":{"$ref":"#/components/schemas/a~1b","nullable":true}}]}}}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer server.Close()
	engine := compileTest(t, api.Source{URL: server.URL, Document: doc})
	for _, args := range []string{`{"query":{"q":null}}`, `{"query":{"q":3}}`} {
		if _, err := engine.Call(context.Background(), server.Client(), nil, "get_items", json.RawMessage(args)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := engine.Call(context.Background(), server.Client(), nil, "get_items", json.RawMessage(`{"query":{"q":2}}`)); err == nil {
		t.Fatal("exclusive bound ignored")
	}
}
