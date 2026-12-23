package agentsession

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestToolWirePreservesUIArtifactAcrossSparseUpdates(t *testing.T) {
	t.Parallel()
	text := `{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Summary","props":{"title":"result","text":"` + strings.Repeat("x", 6000) + `TAIL"}}}}`
	update, err := json.Marshal(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "ui", "rawOutput": text})
	if err != nil {
		t.Fatal(err)
	}
	events := toolWire(t, nil, string(update), `{"sessionUpdate":"tool_call_update","toolCallId":"ui","status":"completed"}`)
	for _, event := range events {
		artifact, ok := toolDetail(t, event)["uiArtifact"].(map[string]any)
		encoded, err := json.Marshal(artifact)
		if !ok || err != nil || len(encoded) <= 4096 || !strings.Contains(string(encoded), "TAIL") {
			t.Fatal("full UI artifact did not survive sparse update")
		}
	}
}
