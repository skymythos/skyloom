package openapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func documentServers(servers any) string {
	var doc map[string]any
	_ = json.Unmarshal([]byte(minimalDocument(map[string]any{})), &doc)
	doc["servers"] = servers
	data, _ := json.Marshal(doc)
	return string(data)
}

func TestResolveSourceServerSelection(t *testing.T) {
	servers := []any{map[string]any{"url": "https://{region}.example.com/{version}", "variables": map[string]any{"region": map[string]any{"default": "eu"}, "version": map[string]any{"default": "v2"}}}, map[string]any{"url": "https://second.example.com"}}
	cases := []struct {
		name, url, documentURL, target string
		servers                        any
	}{
		{"first server and defaults", "", "", "https://eu.example.com/v2", servers},
		{"explicit wins", "https://explicit.example.com/base", "", "https://explicit.example.com/base", servers},
		{"explicit keeps query", "https://explicit.example.com/base?units=metric", "", "https://explicit.example.com/base?units=metric", servers},
		{"explicit ignores unused malformed server", "https://explicit.example.com", "", "https://explicit.example.com", []any{map[string]any{"url": "{unused}"}}},
		{"root relative", "", "https://docs.example.com/spec/openapi.json", "https://docs.example.com/api", []any{map[string]any{"url": "/api"}}},
		{"directory relative", "", "https://docs.example.com/spec/openapi.json?signature=x", "https://docs.example.com/spec/api", []any{map[string]any{"url": "api"}}},
		{"parent relative", "", "https://docs.example.com/spec/openapi.json", "https://docs.example.com/v1", []any{map[string]any{"url": "../v1"}}},
		{"protocol relative", "", "https://docs.example.com/spec.json", "https://api.example.com/v1", []any{map[string]any{"url": "//api.example.com/v1"}}},
		{"empty variable default", "", "", "https://api.example.com/", []any{map[string]any{"url": "https://api.example.com/{version}", "variables": map[string]any{"version": map[string]any{"default": ""}}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			source := api.Source{URL: tc.url, Document: documentServers(tc.servers), DocumentURL: tc.documentURL, Type: "openapi", Headers: map[string]string{"X-Key": "secret"}, Auth: api.Authentication{Type: "header"}, AllowedTools: []string{"get_items"}}
			resolved, err := ResolveSource(source)
			if err != nil {
				t.Fatal(err)
			}
			if resolved.URL != tc.target {
				t.Fatalf("URL=%s want %s", resolved.URL, tc.target)
			}
			if resolved.Document != source.Document || resolved.DocumentURL != tc.documentURL || resolved.Headers["X-Key"] != "secret" || resolved.Auth.Type != "header" || len(resolved.AllowedTools) != 1 {
				t.Fatal("ResolveSource changed unrelated configuration")
			}
		})
	}
}

func TestResolveSourceRejectsUnknownTargets(t *testing.T) {
	cases := []struct {
		name, url, documentURL string
		servers                any
	}{
		{"no servers", "", "", nil}, {"empty servers", "", "", []any{}}, {"invalid servers type", "", "", "wrong"},
		{"invalid server object", "", "", []any{"wrong"}},
		{"missing variable", "", "", []any{map[string]any{"url": "https://{host}/api"}}},
		{"missing default", "", "", []any{map[string]any{"url": "https://{host}/api", "variables": map[string]any{"host": map[string]any{}}}}},
		{"numeric default", "", "", []any{map[string]any{"url": "https://{host}/api", "variables": map[string]any{"host": map[string]any{"default": 42}}}}},
		{"invalid URL", "", "", []any{map[string]any{"url": "https://%"}}},
		{"relative no document", "", "", []any{map[string]any{"url": "/api"}}},
		{"relative invalid document", "", "://bad", []any{map[string]any{"url": "/api"}}},
		{"relative document path", "", "spec/openapi.json", []any{map[string]any{"url": "/api"}}},
		{"non HTTP document", "", "ftp://docs.example/spec", []any{map[string]any{"url": "/api"}}},
		{"opaque absolute", "", "", []any{map[string]any{"url": "https:opaque"}}},
		{"credential URL", "", "", []any{map[string]any{"url": "https://user:pass@api.example"}}},
		{"fragment URL", "", "", []any{map[string]any{"url": "https://api.example#x"}}},
		{"invalid explicit URL", "https://%", "", []any{map[string]any{"url": "https://valid.example"}}},
		{"no cascading expansion", "", "", []any{map[string]any{"url": "https://{a}/api", "variables": map[string]any{"a": map[string]any{"default": "{b}"}, "b": map[string]any{"default": "api.example"}}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ResolveSource(api.Source{URL: tc.url, DocumentURL: tc.documentURL, Document: documentServers(tc.servers)}); err == nil {
				t.Fatal("unknown or invalid target accepted")
			}
		})
	}
	if _, err := ResolveSource(api.Source{URL: "https://api.example", Document: "broken document"}); err == nil {
		t.Fatal("invalid document accepted")
	}
}

// Source.URL 留空时，编译和执行必须使用同一个文档 server，不从模型输入选择目标。
func TestCompileUsesResolvedDocumentServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/items" {
			t.Errorf("path=%s", r.URL.Path)
		}
		w.WriteHeader(204)
	}))
	defer server.Close()
	doc := documentServers([]any{map[string]any{"url": "/v2"}})
	source := api.Source{Document: doc, DocumentURL: server.URL + "/spec.json"}
	engine := compileTest(t, source)
	if _, err := engine.Call(context.Background(), server.Client(), nil, "get_items", nil); err != nil {
		t.Fatal(err)
	}
	resolved, err := ResolveSource(source)
	if err != nil {
		t.Fatal(err)
	}
	if engine.base.String() != resolved.URL {
		t.Fatalf("Compile=%s ResolveSource=%s", engine.base, resolved.URL)
	}
}

func TestRejectsLocalServerOverrides(t *testing.T) {
	cases := []string{
		`{"/items":{"servers":[{"url":"https://elsewhere.example"}],"get":{}}}`,
		`{"/items":{"get":{"servers":[{"url":"https://elsewhere.example"}]}}}`,
		`{"/items":{"servers":[],"get":{}}}`,
		`{"/items":{"get":{"servers":null}}}`,
		`{"/items":{"$ref":"#/components/pathItems/items"}}`,
		`{"/items":{"get":{"$ref":"#/components/x-operations/get"}}}`,
	}
	components := `"components":{"pathItems":{"items":{"servers":[],"get":{}}},"x-operations":{"get":{"servers":[]}}}`
	for _, paths := range cases {
		t.Run(paths, func(t *testing.T) {
			doc := `{"openapi":"3.1.0",` + components + `,"paths":` + paths + `}`
			source := api.Source{URL: "https://explicit.example", Document: doc}
			if _, err := ResolveSource(source); err == nil || !strings.Contains(err.Error(), "servers override is unsupported") {
				t.Fatalf("ResolveSource error=%v", err)
			}
			if _, err := Compile(source); err == nil || !strings.Contains(err.Error(), "servers override is unsupported") {
				t.Fatalf("Compile error=%v", err)
			}
		})
	}
}

func operationDocument(count int, shared bool) string {
	paths := map[string]any{}
	for i := range count {
		var path any = map[string]any{"get": map[string]any{}}
		if shared {
			path = map[string]any{"$ref": "#/components/pathItems/shared"}
		}
		paths[fmt.Sprintf("/operation/%d", i)] = path
	}
	doc := map[string]any{"openapi": "3.1.0", "paths": paths, "components": map[string]any{"pathItems": map[string]any{"shared": map[string]any{"get": map[string]any{}}}}}
	data, _ := json.Marshal(doc)
	return string(data)
}

func TestOperationAndDocumentBudgets(t *testing.T) {
	for _, shared := range []bool{false, true} {
		doc := operationDocument(maxOperations, shared)
		if _, err := ResolveSource(api.Source{URL: "https://api.example", Document: doc}); err != nil {
			t.Fatalf("boundary rejected: %v", err)
		}
		doc = operationDocument(maxOperations+1, shared)
		if _, err := Compile(api.Source{URL: "https://api.example", Document: doc}); err == nil || !strings.Contains(err.Error(), "exceeds 1000 operations") {
			t.Fatalf("operation limit error=%v", err)
		}
	}
	doc := minimalDocument(map[string]any{})
	doc += strings.Repeat(" ", maxDocumentBytes-len(doc))
	if _, err := ResolveSource(api.Source{URL: "https://api.example", Document: doc}); err != nil {
		t.Fatalf("document boundary rejected: %v", err)
	}
	if _, err := Compile(api.Source{URL: "https://api.example", Document: doc + " "}); err == nil || !strings.Contains(err.Error(), "exceeds 2MiB") {
		t.Fatalf("document limit error=%v", err)
	}
}
