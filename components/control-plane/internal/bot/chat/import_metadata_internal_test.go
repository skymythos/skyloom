package workspaceagent

import "testing"

func TestImportMetadataSourceAndRuntimeCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name, source, runtime, wantRuntime string
		valid                              bool
	}{
		{"empty defaults", "", "", DefaultMainAgentRuntime, true},
		{"codex format", "codex", "", "codex", true},
		{"claude format", "claude", "", "claude", true},
		{"explicit runtime overrides source", "codex", "pi", "pi", true},
		{"unknown source", "unknown", "pi", "pi", false},
		{"runtime is not import format", "pi", "", "", false},
		{"unknown runtime", "claude", "unknown", "unknown", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := ImportConversationRequest{WorkspaceID: "ws", IdempotencyKey: "key", Source: tc.source, RuntimeID: tc.runtime}
			if got := validImportMetadata(&q); got != tc.valid || q.RuntimeID != tc.wantRuntime {
				t.Fatalf("valid=%v runtime=%q; want valid=%v runtime=%q", got, q.RuntimeID, tc.valid, tc.wantRuntime)
			}
		})
	}
}
