package projectmemory

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

func TestNativeProjectSourcesPreserveReferencesAndFailClosed(t *testing.T) {
	scope := Scope{UserID: "alice", WorkspaceID: "ws", ProjectID: "project"}
	for _, test := range []struct{ kind, uri string }{{"conversation_ref", "conversation:c/turn:t"}, {"workflow", "task:task/worknode:build/attempt:1"}} {
		doc := store.Document{
			BodyMarkdown: "Fact",
			SourceRef:    map[string]any{"kind": test.kind, "uri": test.uri, "workspaceId": "ws"},
		}
		value, err := projectEntry(scope, doc)
		if err != nil || value.SourceKind != test.kind || value.SourceURI != test.uri {
			t.Fatalf("missing source: %+v %v", value, err)
		}
		if test.kind == "conversation_ref" && (value.SourceConversationID != "c" || value.SourceTurnID != "t") {
			t.Fatalf("missing turn source: %+v", value)
		}
	}
	for _, source := range []any{"corrupt", map[string]any{"workspaceId": "foreign"}, map[string]any{"kind": "conversation_ref", "uri": "bad"}} {
		if _, err := projectEntry(scope, store.Document{Metadata: map[string]any{"source": source}}); err == nil {
			t.Fatalf("unsafe source accepted: %+v", source)
		}
	}
	if _, err := projectEntry(scope, store.Document{Metadata: map[string]any{"fusion": "corrupt"}}); err == nil {
		t.Fatal("corrupt projection accepted")
	}
}
