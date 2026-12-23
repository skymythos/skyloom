package agentconversation

import (
	"encoding/json"
	"errors"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestAutomaticRootFinalProjectionCannotBeReplacedByChild(t *testing.T) {
	t.Parallel()
	s, c := prepareDirectDispatchMembers(t)
	q := directRequest("member-a", "root")
	if _, err := s.DirectDispatch(t.Context(), c.WorkspaceID, c.ID, "human-root", q); err != nil {
		t.Fatal(err)
	}
	update := func(id, state, invocation, text string) {
		t.Helper()
		var raw []byte
		if err := s.db.QueryRowContext(t.Context(), `SELECT document FROM collaboration WHERE kind='member' AND id=?`, id).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var v map[string]any
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		revision := uint64(v["revision"].(float64))
		v["revision"] = revision + 1
		v["status"] = state
		v["_invocationTurnId"] = q.TurnID
		v["lastInvocationId"] = invocation
		v["lastOutput"] = text
		if _, err := s.Collaboration(t.Context(), c.WorkspaceID, c.ID, "members.update", api.Collaboration{ID: id, Revision: revision, Value: encode(v), Event: encode(map[string]any{"id": id + "-" + state + "-" + invocation, "conversationId": c.ID, "actorUserId": "owner"})}); err != nil {
			t.Fatal(err)
		}
	}
	update("member-a", "working", "initial", "")
	update("member-b", "working", "child", "")
	update("member-b", "ready", "child", "child must not replace parent")
	detail, err := s.Detail(t.Context(), c.WorkspaceID, c.ID)
	if err != nil || detail.Turns[0].Status != "running" || len(detail.Messages) != 1 {
		t.Fatalf("child stole parent reply: %+v %v", detail, err)
	}
	update("member-a", "ready", "initial", "waiting for members")
	update("member-a", "working", "continuation", "")
	update("member-a", "ready", "continuation", "final combined result")
	detail, err = s.Detail(t.Context(), c.WorkspaceID, c.ID)
	if err != nil || detail.Messages[1].Text != "waiting for members" {
		t.Fatalf("interim result unexpectedly overwritten: %+v %v", detail, err)
	}
	final := api.CollaborationFinalization{RootID: "root", TurnID: q.TurnID, SessionID: "member-a", InvocationID: "continuation"}
	for range 2 {
		if err = s.FinalizeCollaboration(t.Context(), c.WorkspaceID, c.ID, final); err != nil {
			t.Fatal(err)
		}
	}
	detail, err = s.Detail(t.Context(), c.WorkspaceID, c.ID)
	if err != nil || len(detail.Messages) != 2 || len(detail.Turns) != 1 || detail.Messages[1].Text != "final combined result" || detail.Messages[1].Sender.SessionID != "member-a" {
		t.Fatalf("final projection: %+v %v", detail, err)
	}
	count := 0
	for _, e := range detail.Events {
		if e.Type == "collaboration.completed" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("duplicate terminal projection: %d", count)
	}
	final.RootID = "another-root"
	final.SessionID = "member-b"
	final.InvocationID = "child"
	if err = s.FinalizeCollaboration(t.Context(), c.WorkspaceID, c.ID, final); !errors.Is(err, ErrForbidden) {
		t.Fatalf("child final replaced parent: %v", err)
	}
	final.RootID = "root"
	final.SessionID = "member-a"
	final.InvocationID = "initial"
	if err = s.FinalizeCollaboration(t.Context(), c.WorkspaceID, c.ID, final); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed replay accepted: %v", err)
	}
}
