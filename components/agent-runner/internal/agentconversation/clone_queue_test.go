package agentconversation

import (
	"encoding/json"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestRepositoryBindingCloneQueuePersistsAndRunsOnlyTwo(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c := sessionCreationConversation("multi-repo", "")
	if _, err := s.Prepare(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	request := func(id string) api.Request {
		return api.Request{Operation: "clone.create", WorkspaceID: "workspace", ConversationID: c.ID, Limit: 20, Value: encode(map[string]any{"id": id, "UserID": "owner", "WorkspaceID": "workspace", "ConversationID": c.ID, "RequestID": id, "RequestSHA256": id, "DestinationKey": id, "state": "queued", "createdAt": time.Now().UTC()})}
	}
	result := func(v any) cloneQueueResponse {
		var out cloneQueueResponse
		if err := json.Unmarshal(encode(v), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, id := range []string{"first", "second", "third"} {
		v, err := s.Clone(t.Context(), request(id))
		if err != nil {
			t.Fatal(err)
		}
		out := result(v)
		if id == "third" {
			if out.Fresh || out.Record.State != "queued" {
				t.Fatalf("third started early: %+v", out)
			}
		} else if !out.Fresh || out.Record.State != "running" {
			t.Fatalf("initial job: %+v", out)
		}
	}
	claim := api.Request{Operation: "clone.claim", WorkspaceID: "workspace", ConversationID: c.ID}
	v, err := s.Clone(t.Context(), claim)
	if err != nil || result(v).Fresh {
		t.Fatalf("oversubscribed: %v %v", v, err)
	}
	root := s.root
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	_, err = s.Clone(t.Context(), api.Request{Operation: "clone.complete", WorkspaceID: "workspace", ConversationID: c.ID, TurnID: "first", Status: "succeeded"})
	if err != nil {
		t.Fatal(err)
	}
	v, err = s.Clone(t.Context(), claim)
	if err != nil {
		t.Fatal(err)
	}
	out := result(v)
	if !out.Fresh || out.Record.ID != "third" || out.Record.State != "running" {
		t.Fatalf("queued job not resumed: %+v", out)
	}
	v, err = s.Clone(t.Context(), claim)
	if err != nil || result(v).Fresh {
		t.Fatalf("claimed twice: %+v %v", v, err)
	}
	replay, err := s.Clone(t.Context(), request("third"))
	if err != nil || result(replay).Fresh {
		t.Fatalf("replay dispatched twice: %+v %v", replay, err)
	}
}

type cloneQueueResponse struct {
	Fresh  bool
	Record struct{ ID, State string }
}

func TestExpiredCloneRefreshesTerminalTimeAndDoesNotDispatchAgain(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	c := sessionCreationConversation("expired-clone", "")
	if _, err := s.Prepare(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	old := time.Now().UTC().Add(-time.Hour)
	request := api.Request{Operation: "clone.create", WorkspaceID: "workspace", ConversationID: c.ID, Limit: 20, Value: encode(map[string]any{"id": "expired", "UserID": "owner", "WorkspaceID": "workspace", "ConversationID": c.ID, "RequestID": "expired", "RequestSHA256": "digest", "DestinationKey": "repo", "state": "queued", "createdAt": old, "updatedAt": old})}
	if _, err := s.Clone(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE collaboration SET document=json_set(document,'$.LeaseUntil',?) WHERE id='expired'`, old.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	before := time.Now().UTC()
	value, err := s.Clone(t.Context(), api.Request{Operation: "clone.list", WorkspaceID: "workspace", ConversationID: c.ID})
	if err != nil {
		t.Fatal(err)
	}
	var jobs []struct {
		State     string
		UpdatedAt time.Time
	}
	if err = json.Unmarshal(encode(value), &jobs); err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 || jobs[0].State != "interrupted" || jobs[0].UpdatedAt.Before(before) {
		t.Fatalf("expired state/time: %+v", jobs)
	}
	value, err = s.Clone(t.Context(), api.Request{Operation: "clone.claim", WorkspaceID: "workspace", ConversationID: c.ID})
	if err != nil {
		t.Fatal(err)
	}
	var result cloneQueueResponse
	if err = json.Unmarshal(encode(value), &result); err != nil || result.Fresh {
		t.Fatalf("unknown execution replayed: %+v %v", result, err)
	}
}
