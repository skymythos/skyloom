package agentconversation

import (
	"encoding/json"
	"errors"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/clibroker"
)

func TestConnectorAuthorizationEventPersistsWithinRunningWorkspaceTurn(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	accepted := fixture("connector-authorization")
	if _, _, err := store.Accept(t.Context(), accepted, "source"); err != nil {
		t.Fatal(err)
	}
	required := clibroker.AuthorizationRequired{WorkspaceID: "workspace", Provider: "feishu", ConnectionID: "connection", Reason: "missing_scope", MissingScopes: []string{"docx:document:create"}}
	data, _ := json.Marshal(required)
	event := api.Event{Type: clibroker.AuthorizationRequiredEventType, Data: data}
	if err := store.AppendPlatformEvent(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, event); !errors.Is(err, ErrConflict) {
		t.Fatalf("queued turn accepted authorization recovery: %v", err)
	}
	if err := store.Start(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.AppendPlatformEvent(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, event); err != nil {
		t.Fatal(err)
	}
	detail, err := store.Detail(t.Context(), "workspace", accepted.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, persisted := range detail.Events {
		if persisted.Type == clibroker.AuthorizationRequiredEventType {
			found = string(persisted.Data) == string(data)
		}
	}
	if !found {
		t.Fatal("authorization recovery event lost from durable conversation")
	}
	required.WorkspaceID = "foreign"
	event.Data, _ = json.Marshal(required)
	if err := store.AppendPlatformEvent(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, event); !errors.Is(err, ErrInvalid) {
		t.Fatalf("foreign workspace recovery accepted: %v", err)
	}
	event.Data = json.RawMessage(`{"workspaceId":"workspace","reason":"unknown"}`)
	if err := store.AppendPlatformEvent(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, event); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid recovery accepted: %v", err)
	}
	if err := store.AppendNative(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, native.Event{Sequence: 1, Kind: "completed", Text: "done"}); err != nil {
		t.Fatal(err)
	}
	event.Data = data
	if err := store.AppendPlatformEvent(t.Context(), "workspace", accepted.Conversation.ID, accepted.Turn.ID, event); !errors.Is(err, ErrConflict) {
		t.Fatalf("terminal turn accepted recovery: %v", err)
	}
}
