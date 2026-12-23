package agentconversation

import (
	"slices"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestThreadUIOnlyContentIsFinalDeliveryEvidence(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	project, parent, _ := threadFixture(t, store)
	thread := createThreadFixture(t, store, threadCreateRequest(project, parent, "ui-only-delivery"))
	input := threadAcceptance(t, store, thread, "ui-only-delivery")
	accepted, _, err := store.Accept(t.Context(), input, "ui-only-delivery")
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Start(t.Context(), thread.WorkspaceID, thread.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = store.AppendNativeBatch(t.Context(), thread.WorkspaceID, thread.ID, accepted.Turn.ID, []native.Event{contentTool(1, "show", "最终UI"), {Sequence: 2, Kind: "completed"}}); err != nil {
		t.Fatal(err)
	}
	message := storedContentMessage(t, store, accepted.Turn.ID+"-reply")
	delivery, err := threadDelivery(t.Context(), store.db, thread, "")
	if err != nil || delivery.OutputRef != "message:"+message.ID || delivery.OutputDigest != digest(message.Content) || slices.Contains(delivery.MissingEvidence, "final_output") {
		t.Fatalf("UI-only output was treated as missing: %+v %v", delivery, err)
	}
}
