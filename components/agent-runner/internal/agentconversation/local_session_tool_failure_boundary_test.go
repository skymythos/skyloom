package agentconversation

import (
	"encoding/json"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestLocalSessionFrozenSkillAndPresentationRejectUnsafeInputs(t *testing.T) {
	t.Parallel()
	store, server, run, _ := localSessionToolFixture(t, true)
	request, closeTools, err := server.openLocalSessionTools(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	defer closeTools()
	client := sessionToolClient(t, request.MCPServers[0])
	for _, args := range []map[string]any{
		{"skillId": "private", "path": "SKILL.md"},
		{"skillId": "missing", "path": "SKILL.md"},
		{"skillId": "public", "path": "../secret"},
		{"skillId": "public", "path": "absent"},
		{"skillId": "public", "offset": -1},
		{"skillId": "public", "path": "SKILL.md", "unexpected": "x"},
	} {
		callLocalSessionTool(t, client, native.SessionToolSkillRead, args, true)
	}
	for _, args := range []map[string]any{
		{"schemaVersion": "fusion.ui/1", "catalogVersion": "fusion.console/1", "spec": map[string]any{"root": map[string]any{"component": "Button", "key": "root"}}},
		{"schemaVersion": "fusion.ui/1", "catalogVersion": "fusion.console/1", "spec": map[string]any{"root": map[string]any{"component": "Summary", "key": "root", "props": map[string]any{"title": "Title"}}}},
		{"schemaVersion": "fusion.ui/1", "catalogVersion": "fusion.console/1", "spec": map[string]any{"root": map[string]any{"component": "Summary", "key": "root", "props": map[string]any{"title": "Title", "text": "Text"}}}, "unexpected": "x"},
	} {
		callLocalSessionTool(t, client, native.SessionToolPresentUI, args, true)
	}
	events, err := store.Events(t.Context(), run.WorkspaceID, run.ConversationID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	failed := 0
	for _, event := range events {
		if event.Type != api.RuntimeUsageEventType {
			continue
		}
		var usage native.RuntimeUsageEvent
		if err = json.Unmarshal(event.Data, &usage); err != nil {
			t.Fatal(err)
		}
		if usage.Kind == native.RuntimeUsageSkillRead {
			t.Fatalf("invalid skill access recorded as read: %+v", usage)
		}
		if usage.Kind == native.RuntimeUsageMCPEnd {
			if usage.Status != "failed" {
				t.Fatalf("invalid UI reported success: %+v", usage)
			}
			failed++
		}
	}
	if failed != 3 {
		t.Fatalf("missing failed UI observations: %d", failed)
	}
}
