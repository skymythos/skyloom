package operation

import (
	"strings"
	"testing"
)

func visibilityCatalog(t *testing.T) *Catalog {
	t.Helper()
	catalog, err := newCatalog([]byte(`{"components":{"schemas":{}},"operations":[
		{"operationId":"aEmbedding","method":"GET","path":"/api/v1/embedding-gateway/options","executable":true,"readOnly":true},
		{"operationId":"bKnowledge","method":"GET","path":"/api/v1/knowledge-base/list-accessible","executable":true,"readOnly":true},
		{"operationId":"cKnowledge","method":"GET","path":"/api/v1/knowledge-base/get","executable":true,"readOnly":true}
	]}`))
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func TestCatalogVisibilityFiltersBeforeSearchLimit(t *testing.T) {
	catalog := visibilityCatalog(t)
	allowed := func(definition Definition) bool {
		return !strings.HasPrefix(definition.Path, "/api/v1/embedding-")
	}
	results := catalog.SearchAllowed("", 2, allowed)
	if len(results) != 2 || results[0].OperationID != "bKnowledge" || results[1].OperationID != "cKnowledge" {
		t.Fatalf("hidden operation consumed a result slot: %#v", results)
	}
	if original := catalog.Search("", 2); len(original) != 2 || original[0].OperationID != "aEmbedding" {
		t.Fatalf("unfiltered catalog changed: %#v", original)
	}
	if found := catalog.SearchAllowed("aEmbedding", 2, allowed); len(found) != 0 {
		t.Fatalf("exact name disclosed hidden operation: %#v", found)
	}
}

func TestCatalogVisibilityHidesDirectDescriptionWithoutMutatingCatalog(t *testing.T) {
	catalog := visibilityCatalog(t)
	allowed := func(definition Definition) bool { return definition.OperationID != "aEmbedding" }
	if raw, ok := catalog.DescribeAllowed("aEmbedding", allowed); ok || len(raw) != 0 {
		t.Fatalf("hidden contract disclosed: %s", raw)
	}
	if raw, ok := catalog.DescribeAllowed("bKnowledge", allowed); !ok || len(raw) == 0 {
		t.Fatalf("visible contract missing: %s", raw)
	}
	if raw, ok := catalog.Describe("aEmbedding"); !ok || len(raw) == 0 {
		t.Fatal("visibility filter removed the underlying operation")
	}
}
