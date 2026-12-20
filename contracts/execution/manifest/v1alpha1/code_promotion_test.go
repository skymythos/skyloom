package v1alpha1

import "testing"

func TestCodePromotionOrder(t *testing.T) {
	for _, tc := range []struct {
		name         string
		dependencies map[string][]string
		writers      []string
		invalid      bool
	}{
		{"parallel analysis", map[string][]string{"a": nil, "b": nil}, nil, false},
		{"single writer", map[string][]string{"a": nil, "b": nil}, []string{"a"}, false},
		{"direct chain", map[string][]string{"a": nil, "b": {"a"}}, []string{"a", "b"}, false},
		{"through verification", map[string][]string{"a": nil, "check": {"a"}, "fix": {"check"}}, []string{"fix", "a"}, false},
		{"independent writes", map[string][]string{"a": nil, "b": nil}, []string{"a", "b"}, true},
		{"unequal depth still unordered", map[string][]string{"a": nil, "read": nil, "b": {"read"}}, []string{"a", "b"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateCodePromotionOrder(tc.dependencies, tc.writers); (err != nil) != tc.invalid {
				t.Fatalf("unexpected promotion order result: %v", err)
			}
		})
	}
}
