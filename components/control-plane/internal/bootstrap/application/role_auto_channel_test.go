package application

import (
	"testing"
)

func TestHistoricalGroupContextIsPrefixedOnce(t *testing.T) {
	t.Parallel()
	got := withSharedContext("继续做", "选中的结论", "abc")
	if got == "继续做" || len(got) <= len("继续做") {
		t.Fatalf("context was not attached: %s", got)
	}
	if withSharedContext("继续做", "  ", "abc") != "继续做" {
		t.Fatal("empty group context changed the instruction")
	}
}
