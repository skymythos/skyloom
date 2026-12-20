package agentconversation

import (
	"errors"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestAppendPlatformRuntimeUsageValidatesAndPersists(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	accepted := fixture("runtime-usage")
	if _, _, err := store.Accept(t.Context(), accepted, "source"); err != nil {
		t.Fatal(err)
	}
	if err := store.Start(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	invalid := api.Event{Type: api.RuntimeUsageEventType, Data: encode(api.RuntimeUsageEvent{SchemaVersion: 1, EventID: "event-a", Kind: "mcp.start", ID: "skymythos-platform", Name: "SkyMythos Platform"})}
	if err := store.AppendPlatformEvent(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, invalid); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing call ID: %v", err)
	}
	valid := api.Event{Type: api.RuntimeUsageEventType, Data: encode(api.RuntimeUsageEvent{SchemaVersion: 1, EventID: "event-a", Kind: "mcp.start", ID: "skymythos-platform", Name: "SkyMythos Platform", CallID: "call-a"})}
	if err := store.AppendPlatformEvent(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, valid); err != nil {
		t.Fatal(err)
	}
	detail, err := store.Detail(t.Context(), "workspace", accepted.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, event := range detail.Events {
		found = found || event.Type == api.RuntimeUsageEventType && event.TurnID == accepted.Turn.ID
	}
	if !found {
		t.Fatal("runtime usage event missing from persisted conversation")
	}
}
