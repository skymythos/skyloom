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

// 白名单只暴露一个工具时，其 Schema 不得携带其他 operation、security 或无关定义。
func TestSchemaContainsOnlyReachableDefinitions(t *testing.T) {
	const doc = `{
	"openapi":"3.1.0",
	"components":{"schemas":{
	  "Node":{"type":"object","required":["name"],"properties":{"name":{"type":"string"},"child":{"$ref":"#/components/schemas/Node"}}},
	  "Unused":{"description":"unused-schema-secret-marker","type":"object"}
	},"securitySchemes":{"unused":{"type":"apiKey","in":"header","name":"X-Unused","description":"unused-security-secret-marker"}}},
	"paths":{
	  "/nodes":{"post":{"operationId":"createNode","requestBody":{"required":true,"content":{"application/json":{"schema":{"$ref":"#/components/schemas/Node"}}}}}},
	  "/secret":{"get":{"operationId":"secretOperation","description":"unused-operation-secret-marker","parameters":[{"name":"q","in":"query","schema":{"$ref":"#/components/schemas/Unused"}}]}}
	}}
	`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer server.Close()
	engine := compileTest(t, api.Source{URL: server.URL, Document: doc})
	tool := engine.Tools()[0]
	if tool.Name != "createNode" {
		t.Fatalf("unexpected tool %s", tool.Name)
	}
	data, _ := json.Marshal(tool.InputSchema)
	for _, marker := range []string{"unused-schema-secret-marker", "unused-operation-secret-marker", "unused-security-secret-marker", "secretOperation", "/secret"} {
		if strings.Contains(string(data), marker) {
			t.Fatalf("unreachable document content leaked: %s", marker)
		}
	}
	definitions := object(object(tool.InputSchema)["$defs"])
	if len(definitions) != 1 {
		t.Fatalf("recursive definition expanded: %s", data)
	}
	if _, err := engine.Call(context.Background(), server.Client(), nil, "createNode", json.RawMessage(`{"body":{"name":"parent","child":{"name":"child"}}}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Call(context.Background(), server.Client(), nil, "createNode", json.RawMessage(`{"body":{"name":"parent","child":{"name":3}}}`)); err == nil {
		t.Fatal("recursive schema no longer validates")
	}
}

func TestSchemaGraphDeduplicatesMutualReferences(t *testing.T) {
	const doc = `{"openapi":"3.1.0","components":{"schemas":{"A":{"type":"object","properties":{"b":{"$ref":"#/components/schemas/B"}}},"B":{"type":"object","properties":{"a":{"$ref":"#/components/schemas/A"}}}}},"paths":{"/items":{"get":{"parameters":[{"name":"one","in":"query","schema":{"$ref":"#/components/schemas/A"}},{"name":"two","in":"query","schema":{"$ref":"#/components/schemas/A"}}]}}}}`
	engine := compileTest(t, api.Source{URL: "https://api.example", Document: doc})
	schema := object(engine.Tools()[0].InputSchema)
	if len(object(schema["$defs"])) != 2 {
		t.Fatalf("definitions duplicated: %v", schema)
	}
	properties := object(object(object(schema["properties"])["query"])["properties"])
	if str(object(properties["one"])["$ref"]) != str(object(properties["two"])["$ref"]) {
		t.Fatal("same reference got different definitions")
	}
}

func TestSchemaWithoutReferencesOmitsDefinitions(t *testing.T) {
	engine := compileTest(t, api.Source{URL: "https://api.example", Document: minimalDocument(map[string]any{})})
	if _, exists := object(engine.Tools()[0].InputSchema)["$defs"]; exists {
		t.Fatal("unreferenced document attached")
	}
}

func TestNestedDefinitionsAreOnlyCopiedWhenReachable(t *testing.T) {
	const doc = `{"openapi":"3.1.0","components":{"schemas":{"Root":{"type":"object","$defs":{"Used":{"type":"integer"},"Unused":{"description":"nested-unused-marker","type":"string"}},"properties":{"value":{"$ref":"#/components/schemas/Root/$defs/Used"}}}}},"paths":{"/items":{"get":{"parameters":[{"name":"filter","in":"query","schema":{"$ref":"#/components/schemas/Root"}}]}}}}`
	engine := compileTest(t, api.Source{URL: "https://api.example", Document: doc})
	schema := object(engine.Tools()[0].InputSchema)
	data, _ := json.Marshal(schema)
	if strings.Contains(string(data), "nested-unused-marker") {
		t.Fatal("unreachable nested definition leaked")
	}
	if len(object(schema["$defs"])) != 2 {
		t.Fatalf("reachable nested definition lost: %s", data)
	}
}
