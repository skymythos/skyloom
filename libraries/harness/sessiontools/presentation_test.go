package sessiontools

import "testing"

func TestPresentationNodeLimits(t *testing.T) {
	for _, tc := range []struct {
		count, depth int
		want         bool
	}{
		{255, 12, true}, {256, 12, false}, {0, 13, false},
	} {
		count := tc.count
		if got := validPresentationNode("text", tc.depth, &count); got != tc.want || count != tc.count+1 {
			t.Fatalf("count=%d depth=%d: got=%v final count=%d", tc.count, tc.depth, got, count)
		}
	}
	count := 0
	if !validPresentationNode([]any{"a", []any{"b"}}, 0, &count) || count != 4 {
		t.Fatalf("nested lists count=%d", count)
	}
}
