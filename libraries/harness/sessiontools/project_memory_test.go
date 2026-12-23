package sessiontools

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectMemoryKeepsIdentityAndSourceAcrossTurns(t *testing.T) {
	scope := ProjectToolScope{UserID: "user-a", WorkspaceID: "workspace-a", ProjectID: "project-a", ConversationID: "main", TurnID: "first-turn"}
	var saved []api.ProjectMemory
	call := func(_ context.Context, user string, q api.Request) (json.RawMessage, error) {
		if user != scope.UserID || q.WorkspaceID != scope.WorkspaceID || q.ProjectID != scope.ProjectID {
			t.Fatalf("scope escaped: user=%s request=%+v", user, q)
		}
		if q.Operation == "project.memory.recall" {
			var query api.ProjectMemoryRecallRequest
			if json.Unmarshal(q.Value, &query) != nil || query.ExactTitle != "结论" || query.ExactContent != "已核验" {
				t.Fatalf("remember must query exact content: %s", q.Value)
			}
			return json.RawMessage(`[]`), nil
		}
		var memory api.ProjectMemory
		if q.Operation != "project.memory.upsert" || json.Unmarshal(q.Value, &memory) != nil || q.IdempotencyKey == "" {
			t.Fatalf("unexpected mutation: %+v", q)
		}
		saved = append(saved, memory)
		return q.Value, nil
	}
	for _, turn := range []string{"first-turn", "second-turn"} {
		scope.TurnID = turn
		if _, err := ProjectMemory(t.Context(), call, scope, native.SessionToolProjectMemoryRemember, json.RawMessage(`{"title":" 结论 ","content":" 已核验 "}`)); err != nil {
			t.Fatal(err)
		}
	}
	if len(saved) != 2 || saved[0].ID != saved[1].ID || saved[0].SourceTurnID != "first-turn" || saved[1].SourceTurnID != "second-turn" || saved[0].SourceConversationID != "main" {
		t.Fatalf("stable identity or trusted provenance changed: %+v", saved)
	}
}

func TestProjectMemoryExactDuplicateDoesNotWrite(t *testing.T) {
	scope := ProjectToolScope{UserID: "user", WorkspaceID: "workspace", ProjectID: "project", ConversationID: "main", TurnID: "new-turn"}
	memory := api.ProjectMemory{ID: "existing", Title: "title", Content: "content", SourceTurnID: "original-turn", Revision: 7}
	reads := 0
	call := func(_ context.Context, _ string, q api.Request) (json.RawMessage, error) {
		if q.Operation != "project.memory.recall" {
			t.Fatalf("duplicate must not be overwritten: %+v", q)
		}
		reads++
		return json.Marshal([]api.ProjectMemory{memory})
	}
	out, err := ProjectMemory(t.Context(), call, scope, native.SessionToolProjectMemoryRemember, json.RawMessage(`{"title":"title","content":"content"}`))
	var result api.ProjectMemory
	if err != nil || json.Unmarshal(out, &result) != nil || result.ID != memory.ID || result.Revision != 7 || result.SourceTurnID != "original-turn" || reads != 1 {
		t.Fatalf("duplicate=%s err=%v reads=%d", out, err, reads)
	}
}

func TestProjectMemoryAuthorityFailureCannotBecomeEmptyRecall(t *testing.T) {
	scope := ProjectToolScope{UserID: "user", WorkspaceID: "workspace", ProjectID: "project", ConversationID: "main", TurnID: "turn"}
	failure := errors.New("authority unavailable")
	for _, value := range []struct {
		name string
		raw  json.RawMessage
		err  error
		want error
	}{{"unavailable", nil, failure, failure}, {"malformed", json.RawMessage(`{`), nil, ErrProjectToolResponse}} {
		t.Run(value.name, func(t *testing.T) {
			calls := 0
			call := func(_ context.Context, _ string, q api.Request) (json.RawMessage, error) {
				calls++
				if q.Operation != "project.memory.recall" {
					t.Fatalf("failed recall performed mutation: %+v", q)
				}
				return value.raw, value.err
			}
			_, err := ProjectMemory(t.Context(), call, scope, native.SessionToolProjectMemoryRemember, json.RawMessage(`{"title":"title","content":"content"}`))
			if !errors.Is(err, value.want) || calls != 1 {
				t.Fatalf("err=%v calls=%d", err, calls)
			}
		})
	}
}

func TestProjectMemoryInvalidInputNeverTouchesAuthority(t *testing.T) {
	scope := ProjectToolScope{UserID: "user", WorkspaceID: "workspace", ProjectID: "project", ConversationID: "main", TurnID: "turn"}
	call := func(context.Context, string, api.Request) (json.RawMessage, error) {
		t.Fatal("invalid input reached authority")
		return nil, nil
	}
	for _, input := range []struct{ name, raw string }{
		{"unknown_tool", `{}`}, {native.SessionToolProjectMemoryRemember, `{"title":" ","content":"content"}`}, {native.SessionToolProjectMemoryRecall, `{`},
	} {
		if _, err := ProjectMemory(t.Context(), call, scope, input.name, json.RawMessage(input.raw)); !errors.Is(err, ErrProjectToolInvalid) {
			t.Fatalf("input=%+v err=%v", input, err)
		}
	}
	scope.ProjectID = ""
	if _, err := ProjectMemory(t.Context(), call, scope, native.SessionToolProjectMemoryRecall, json.RawMessage(`{}`)); !errors.Is(err, ErrProjectToolInvalid) {
		t.Fatalf("unbound scope: %v", err)
	}
}
