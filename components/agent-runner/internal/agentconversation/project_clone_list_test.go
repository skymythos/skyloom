package agentconversation

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func cloneRequestAt(project, id string, created time.Time) api.Request {
	q := projectCloneRequest(project, id)
	var input cloneInput
	_ = json.Unmarshal(q.Value, &input)
	input.CreatedAt, input.UpdatedAt = encode(created), encode(created)
	q.Value = encode(input)
	return q
}

func TestProjectCloneListKeepsOldActiveBeforeTerminalLimit(t *testing.T) {
	t.Parallel()
	for _, legacy := range []bool{false, true} {
		name := "local-running"
		if legacy {
			name = "legacy-queued"
		}
		t.Run(name, func(t *testing.T) {
			s := openTest(t)
			p := createProjectFixture(t, s, "list-active-first")
			old := time.Now().UTC().Add(-time.Hour)
			if legacy {
				record := legacyCloneRecord(p.ID, "active-old", "queued")
				record["createdAt"] = old
				legacyCloneCall(t, s, "clone.legacy.import", record)
			} else if _, err := s.Clone(t.Context(), cloneRequestAt(p.ID, "active-old", old)); err != nil {
				t.Fatal(err)
			}
			records := make([]map[string]any, 101)
			for i := range records {
				records[i] = legacyCloneRecord(p.ID, fmt.Sprintf("history-%03d", i), "succeeded")
				records[i]["createdAt"] = old.Add(time.Minute)
			}
			legacyCloneCall(t, s, "clone.legacy.import", records[:100]...)
			legacyCloneCall(t, s, "clone.legacy.import", records[100:]...)
			for range 2 {
				value, err := s.Clone(t.Context(), api.Request{Operation: "clone.list", WorkspaceID: "workspace", ProjectID: p.ID})
				if err != nil {
					t.Fatal(err)
				}
				var listed []struct{ ID string }
				if err = json.Unmarshal(encode(value), &listed); err != nil || len(listed) != 100 {
					t.Fatalf("project list limit changed: count=%d err=%v", len(listed), err)
				}
				if listed[0].ID != "active-old" {
					t.Fatalf("newer terminal history hid active clone: first=%s", listed[0].ID)
				}
				for i := 1; i < len(listed); i++ {
					if expected := fmt.Sprintf("history-%03d", 101-i); listed[i].ID != expected {
						t.Fatalf("equal timestamps lost stable ID order at %d: got=%s want=%s", i, listed[i].ID, expected)
					}
				}
			}
		})
	}
}

func TestConversationCloneListPreservesCreationOrder(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c := sessionCreationConversation("list-conversation", "")
	if _, err := s.Prepare(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	old := time.Now().UTC().Add(-time.Hour)
	for i, id := range []string{"active-old", "terminal-new"} {
		q := cloneRequestAt("", id, old.Add(time.Duration(i)*time.Minute))
		var input cloneInput
		_ = json.Unmarshal(q.Value, &input)
		input.ConversationID = c.ID
		q.ConversationID, q.Value = c.ID, encode(input)
		if _, err := s.Clone(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Clone(t.Context(), api.Request{Operation: "clone.complete", WorkspaceID: "workspace", ConversationID: c.ID, TurnID: "terminal-new", Status: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	value, err := s.Clone(t.Context(), api.Request{Operation: "clone.list", WorkspaceID: "workspace", ConversationID: c.ID})
	if err != nil {
		t.Fatal(err)
	}
	var listed []struct{ ID string }
	if err = json.Unmarshal(encode(value), &listed); err != nil || len(listed) != 2 || listed[0].ID != "terminal-new" || listed[1].ID != "active-old" {
		t.Fatalf("conversation creation order changed: %+v %v", listed, err)
	}
}
