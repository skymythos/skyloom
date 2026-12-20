package openapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func sharedSchemaDocument(count, padding int, invalidLast bool) string {
	paths := map[string]any{}
	for i := range count {
		var schema any = map[string]any{"$ref": "#/components/schemas/Shared"}
		if invalidLast && i == count-1 {
			schema = map[string]any{"allOf": []any{schema, map[string]any{"type": "invalid"}}}
		}
		body := map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": schema}}}
		op := map[string]any{"operationId": "same-operation-name", "requestBody": body}
		paths[fmt.Sprintf("/operation/%03d", i)] = map[string]any{"post": op}
	}
	doc := map[string]any{"openapi": "3.1.0", "paths": paths, "components": map[string]any{"schemas": map[string]any{"Shared": map[string]any{"type": "string", "description": strings.Repeat("x", padding)}}}}
	data, _ := json.Marshal(doc)
	return string(data)
}

// 共用的大定义只在输入中出现一次；累计预算必须在后续 schema 编译前拒绝放大。
func TestSharedSchemaBudgetStopsBeforeValidatorCompilation(t *testing.T) {
	document := sharedSchemaDocument(3, maxToolDirectoryBytes/3+1024, true)
	if len(document) >= maxDocumentBytes {
		t.Fatal("fixture hit source limit instead of directory budget")
	}
	_, err := Compile(api.Source{URL: "https://api.example", Document: document})
	if err == nil || !strings.Contains(err.Error(), "tool directory exceeds 2MiB") {
		t.Fatalf("expected early directory budget error, got %v", err)
	}
	if strings.Contains(err.Error(), "compile input schema") {
		t.Fatal("oversized tool reached validator compilation")
	}
}

func TestDirectoryBudgetIncludesFinalNamesAndArrayEncoding(t *testing.T) {
	baseline := compileTest(t, api.Source{URL: "https://api.example", Document: sharedSchemaDocument(2, 0, false)})
	encoded, _ := json.Marshal(baseline.Tools())
	padding := (maxToolDirectoryBytes - len(encoded)) / 2
	source := api.Source{URL: "https://api.example", Document: sharedSchemaDocument(2, padding, false)}
	engine := compileTest(t, source)
	encoded, _ = json.Marshal(engine.Tools())
	if len(encoded) > maxToolDirectoryBytes || maxToolDirectoryBytes-len(encoded) > 1 {
		t.Fatalf("encoded directory=%d", len(encoded))
	}
	if engine.toolBytes+2 != len(encoded) {
		t.Fatalf("budget=%d encoded=%d", engine.toolBytes+2, len(encoded))
	}
	if engine.Tools()[1].Name != "same-operation-name_2" {
		t.Fatal("fixture did not exercise final collision suffix")
	}
	source.Document = sharedSchemaDocument(2, padding+1, false)
	if _, err := Compile(source); err == nil || !strings.Contains(err.Error(), "tool directory exceeds 2MiB") {
		t.Fatalf("over-budget directory accepted: %v", err)
	}
}

func TestDirectoryBudgetMatchesSchemaNumberEncoding(t *testing.T) {
	doc := parameterDocument(map[string]any{"name": "n", "in": "query", "schema": map[string]any{"type": "integer", "minimum": json.Number("1e9"), "maximum": json.Number("9007199254740993")}})
	engine := compileTest(t, api.Source{URL: "https://api.example", Document: doc})
	encoded, _ := json.Marshal(engine.Tools())
	if !strings.Contains(string(encoded), `"minimum":1e9`) || !strings.Contains(string(encoded), `"maximum":9007199254740993`) {
		t.Fatalf("numeric schema changed: %s", encoded)
	}
	if len(encoded) != engine.toolBytes+2 {
		t.Fatalf("budget=%d encoded=%d", engine.toolBytes+2, len(encoded))
	}
}
