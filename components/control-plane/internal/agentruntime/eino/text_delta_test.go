package eino

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTextDeltaEmitterPreservesUTF8AndRedactsSplitASCIISecret(t *testing.T) {
	var chunks []string
	emitter := newTextDeltaEmitter("ascii-secret", func(_ context.Context, value string) error {
		if !utf8.ValidString(value) {
			t.Fatalf("callback received invalid UTF-8: %q", value)
		}
		chunks = append(chunks, value)
		return nil
	})
	for _, value := range []string{"你", "好 ascii-", "sec", "ret 世界"} {
		if err := emitter.Emit(t.Context(), value); err != nil {
			t.Fatal(err)
		}
	}
	if err := emitter.Flush(t.Context()); err != nil {
		t.Fatal(err)
	}
	visible := strings.Join(chunks, "")
	if visible != "你好 [REDACTED] 世界" || !utf8.ValidString(visible) {
		t.Fatalf("visible = %q, chunks = %q", visible, chunks)
	}
}
