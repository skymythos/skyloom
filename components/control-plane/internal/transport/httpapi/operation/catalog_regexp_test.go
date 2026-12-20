package operation

import (
	"strings"
	"testing"
)

func TestCatalogPreservesRepositoryDirectoryConstraints(t *testing.T) {
	_, compiler, err := catalogCompiler(catalogJSON)
	if err != nil {
		t.Fatal(err)
	}
	schema, err := compiler.Compile("https://fusion.invalid/operation.schema.json#/components/schemas/ChatRepositoryBinding")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name  string
		valid bool
	}{
		{"", true},
		{"My-Repository_1.0", true},
		{".github", true},
		{strings.Repeat("a", 128), true},
		{".", false},
		{"..", false},
		{".git", false},
		{".fusion", false},
		{"../repo", false},
		{"repo/name", false},
		{"repo\\name", false},
		{"repo name", false},
		{strings.Repeat("a", 129), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := schema.Validate(map[string]any{
				"connectorId": "connector", "repositoryUrl": "https://example.test/repo.git", "directoryName": test.name,
			})
			if (err == nil) != test.valid {
				t.Fatalf("valid=%t, error=%v", test.valid, err)
			}
		})
	}
}

func TestCatalogRejectsInvalidSchemaRegexp(t *testing.T) {
	if _, err := compileSchemaRegexp("["); err == nil {
		t.Fatal("invalid schema regexp accepted")
	}
}
