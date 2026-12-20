package systemskills

import "testing"

func TestBuiltinReturnsIndependentKnowledgeBundle(t *testing.T) {
	first, ok := Builtin("skymythos-kg-query")
	if !ok || first.Version == "" || first.Digest == "" || len(first.Files) == 0 {
		t.Fatal("knowledge bundle unavailable")
	}
	first.Files[0].Content[0] ^= 1
	second, ok := Builtin("skymythos-kg-query")
	if !ok || first.Files[0].Content[0] == second.Files[0].Content[0] {
		t.Fatal("caller can mutate the built-in payload")
	}
	if _, ok := Builtin("unknown"); ok {
		t.Fatal("unknown bundle resolved")
	}
	defaults := DefaultBundles()
	if len(defaults) != 4 {
		t.Fatalf("default bundles count = %d, want 4", len(defaults))
	}
}
