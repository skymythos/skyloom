package observationv1

import (
	"strings"
	"testing"
	"time"
)

func TestFactRejectsUnstableIdentityAndInvalidAmounts(t *testing.T) {
	valid := Fact{ID: "call", WorkspaceID: "w", ExecutionID: "run", Kind: "usage", At: time.Now().UTC()}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Fact){
		func(f *Fact) { f.ID = "" }, func(f *Fact) { f.WorkspaceID = "foreign\x00scope" }, func(f *Fact) { f.ExecutionID = strings.Repeat("x", 4097) },
		func(f *Fact) { f.Kind = "unknown" }, func(f *Fact) { f.At = time.Time{} }, func(f *Fact) { f.InputTokens = -1 }, func(f *Fact) { f.CostMicros = -1 }, func(f *Fact) { f.Quantity = -1 },
	} {
		f := valid
		change(&f)
		if err := f.Validate(); err == nil {
			t.Fatalf("invalid fact accepted: %+v", f)
		}
	}
}
