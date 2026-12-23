package openapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestSchemaKeywordNamesRemainBusinessProperties(t *testing.T) {
	doc := `{"openapi":"3.1.0","paths":{"/items":{"post":{"operationId":"create","requestBody":{"required":true,"content":{"application/json":{"schema":{"type":"object","required":["nullable","$ref","$id"],"properties":{"nullable":{"type":"boolean"},"$ref":{"type":"string"},"$id":{"type":"integer"}},"additionalProperties":false}}}}}}}}`
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["nullable"] != true || body["$ref"] != "business" || body["$id"] != float64(1) {
			t.Errorf("changed body: %v", body)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	engine := compileTest(t, api.Source{URL: server.URL, Document: doc})
	valid := json.RawMessage(`{"body":{"nullable":true,"$ref":"business","$id":1}}`)
	if _, err := engine.Call(context.Background(), server.Client(), nil, "create", valid); err != nil {
		t.Fatal(err)
	}
	invalid := json.RawMessage(`{"body":{"nullable":"wrong","$ref":"business","$id":1}}`)
	if _, err := engine.Call(context.Background(), server.Client(), nil, "create", invalid); err == nil {
		t.Fatal("invalid business field accepted")
	}
	if calls != 1 {
		t.Fatalf("calls = %d; invalid input must not reach upstream", calls)
	}
}

func TestSchemaLiteralDataIsNotInterpretedAsKeywords(t *testing.T) {
	literal := map[string]any{"$ref": "business-value", "$id": "literal-id", "$dynamicRef": "literal-dynamic", "nullable": true, "minimum": json.Number("2"), "exclusiveMinimum": true}
	schema := map[string]any{"type": "object", "properties": map[string]any{"payload": map[string]any{"const": literal, "default": literal, "example": literal, "enum": []any{literal}, "examples": []any{literal}}}}
	op := map[string]any{"requestBody": map[string]any{"content": map[string]any{"application/json": map[string]any{"schema": schema, "examples": map[string]any{"demo": map[string]any{"value": literal}}}}}}
	engine := compileTest(t, api.Source{URL: "https://api.example", Document: minimalDocument(op)})
	body := object(object(object(engine.Tools()[0].InputSchema)["properties"])["body"])
	payload := object(object(body["properties"])["payload"])
	for _, key := range []string{"const", "default", "example", "enum", "examples"} {
		got, err := json.Marshal(payload[key])
		if err != nil {
			t.Fatal(err)
		}
		want, err := json.Marshal(object(object(schema["properties"])["payload"])[key])
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(want) {
			t.Errorf("%s changed: got %s, want %s", key, got, want)
		}
	}
}

func TestSchemaWalkStillValidatesRealReferences(t *testing.T) {
	for _, schema := range []any{map[string]any{"$ref": "https://external.example/schema"}, map[string]any{"$dynamicRef": "#foo"}, map[string]any{"$id": "https://external.example/schema"}} {
		doc := map[string]any{"components": map[string]any{"schemas": map[string]any{"example": schema}}}
		if err := checkReferences(doc, doc); err == nil {
			t.Fatalf("real reference accepted: %v", schema)
		}
	}
	nested := map[string]any{"items": map[string]any{"type": "string", "nullable": true}, "allOf": []any{map[string]any{"type": "number", "minimum": 2, "exclusiveMinimum": true}}}
	normalized := object(normalizeSchema(nested))
	if !reflect.DeepEqual(normalized["items"], map[string]any{"anyOf": []any{map[string]any{"type": "string"}, map[string]any{"type": "null"}}}) {
		t.Fatalf("nullable item lost: %v", normalized)
	}
	if bound := object(normalized["allOf"].([]any)[0])["exclusiveMinimum"]; bound != 2 {
		t.Fatalf("exclusive bound = %v", bound)
	}
}
