package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestLocalConversationListKeepsGroupExecutionsOutOfPersonalNavigation(t *testing.T) {
	rows := []workspaceagent.Conversation{{ID: "private", UserID: "owner", WorkspaceID: "workspace", Type: workspaceagent.ConversationTypeAgentSession}, {ID: "group-old", UserID: "owner", WorkspaceID: "workspace", Type: workspaceagent.ConversationTypeAgentSession}, {ID: "group-current", UserID: "owner", WorkspaceID: "workspace", Type: workspaceagent.ConversationTypeAgentSession}}
	calls := 0
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{Transport: localTransportFunc(func(_ context.Context, owner string, q api.Request) (api.Response, error) {
		if owner != "owner" || q.WorkspaceID != "workspace" || q.Operation != "list" {
			t.Fatalf("wrong authority: %+v", q)
		}
		raw, _ := json.Marshal(rows)
		return api.Response{Data: raw}, nil
	}), GroupExecutions: func(_ context.Context, owner, ws string) (map[string]struct{}, error) {
		calls++
		if owner != "owner" || ws != "workspace" {
			t.Fatalf("wrong group scope: %s %s", owner, ws)
		}
		return map[string]struct{}{"group-old": {}, "group-current": {}}, nil
	}})
	service, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	got, err := service.ListPersonalConversations(t.Context(), "owner", "workspace", workspaceagent.ConversationTypeAgentSession)
	if err != nil || calls != 1 || len(got) != 1 || got[0].ID != "private" {
		t.Fatalf("group executions leaked into personal sessions: %v calls=%d err=%v", got, calls, err)
	}
	all, err := service.ListConversations(t.Context(), "owner", "workspace", workspaceagent.ConversationTypeAgentSession)
	if err != nil || len(all) != 3 {
		t.Fatalf("learning history was filtered: %v %v", all, err)
	}
}
func TestLocalConversationListDoesNotPretendGroupClassificationFailureIsPersonalData(t *testing.T) {
	sentinel := errors.New("group classification unavailable")
	repo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{Transport: localTransportFunc(func(context.Context, string, api.Request) (api.Response, error) {
		return api.Response{Data: json.RawMessage(`[{"id":"group-old","type":"agent_session"}]`)}, nil
	}), GroupExecutions: func(context.Context, string, string) (map[string]struct{}, error) { return nil, sentinel }})
	service, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	got, err := service.ListPersonalConversations(t.Context(), "owner", "workspace", workspaceagent.ConversationTypeAgentSession)
	if !errors.Is(err, sentinel) || got != nil {
		t.Fatalf("classification failure became visible personal data: %v %v", got, err)
	}
}
