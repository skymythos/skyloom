package agentconversation

import (
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestDirectDispatchPersistsInstructionSnapshotAndReplayKeepsOriginal(t *testing.T) {
	t.Parallel()
	store, conversation := prepareDirectDispatchMembers(t)
	dispatch := directRequest("member-a", "frozen")
	dispatch.Instructions = &api.InstructionSnapshot{CapturedAt: time.Now().UTC(), Sources: []api.InstructionSource{{Kind: "personal", ID: "owner", Version: "1", Content: "旧个人规则", Enabled: true}, {Kind: "project", ID: "project-a", Version: "3", Content: "旧项目规则", Enabled: true}}}
	first, err := store.DirectDispatch(t.Context(), conversation.WorkspaceID, conversation.ID, "frozen-key", dispatch)
	if err != nil || first.Acceptance.Turn.Instructions == nil {
		t.Fatalf("first dispatch = %+v, %v", first, err)
	}
	dispatch.Instructions.Sources[0].Content = "新个人规则"
	dispatch.Instructions.Sources[1].Content = "新项目规则"
	replay, err := store.DirectDispatch(t.Context(), conversation.WorkspaceID, conversation.ID, "frozen-key", dispatch)
	if err != nil || replay.Fresh {
		t.Fatalf("replay = %+v, %v", replay, err)
	}
	for _, snapshot := range []*api.InstructionSnapshot{replay.Acceptance.Turn.Instructions} {
		if snapshot == nil || snapshot.Sources[0].Content != "旧个人规则" || snapshot.Sources[1].Content != "旧项目规则" {
			t.Fatalf("replay changed frozen instructions: %+v", snapshot)
		}
	}
	detail, err := store.Detail(t.Context(), conversation.WorkspaceID, conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, turn := range detail.Turns {
		if turn.ID == dispatch.TurnID {
			if turn.Instructions == nil || turn.Instructions.Sources[0].Content != "旧个人规则" || turn.Instructions.Sources[1].Content != "旧项目规则" {
				t.Fatalf("stored turn changed frozen instructions: %+v", turn.Instructions)
			}
			return
		}
	}
	t.Fatal("direct member Turn missing from durable history")
}
