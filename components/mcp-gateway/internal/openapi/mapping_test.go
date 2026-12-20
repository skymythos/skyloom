package openapi

import (
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

func TestExecutionMappingUsesCompiledOperation(t *testing.T) {
	source := api.Source{Type: "openapi", URL: "https://api.test/v1", Auth: api.Authentication{Type: "none"}, Document: `{"openapi":"3.1.0","info":{"title":"test","version":"1"},"paths":{"/pets":{"get":{"operationId":"listPets","responses":{"200":{"description":"ok"}}}}}}`}
	engine, err := Compile(source)
	if err != nil {
		t.Fatal(err)
	}
	mapping := engine.Execution("listPets")
	if mapping == nil || mapping.Type != "openapi" || mapping.Method != "GET" || mapping.Path != "/pets" || mapping.BaseURL != source.URL {
		t.Fatalf("mapping=%+v", mapping)
	}
	if engine.Execution("missing") != nil {
		t.Fatal("unknown tool returned a mapping")
	}
	mapping.Path = "/changed"
	if engine.Execution("listPets").Path != "/pets" {
		t.Fatal("caller altered compiled execution mapping")
	}
}
