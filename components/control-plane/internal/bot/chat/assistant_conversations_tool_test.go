package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type assistantConversationListReaderFunc func(context.Context, string, string, workspaceagent.ConversationType) ([]workspaceagent.Conversation, error)

func (reader assistantConversationListReaderFunc) ListPersonalConversations(ctx context.Context, user, workspace string, kind workspaceagent.ConversationType) ([]workspaceagent.Conversation, error) {
	return reader(ctx, user, workspace, kind)
}

func assistantConversationListFixture(t *testing.T) (*workspaceagent.Service, *chattest.MemoryRepository) {
	t.Helper()
	repository := chattest.NewMemoryRepository()
	at := time.Date(2026, 10, 12, 3, 0, 0, 0, time.UTC)
	values := []workspaceagent.Conversation{
		{ID: "a", UserID: "user-a", WorkspaceID: "workspace-a", Type: workspaceagent.ConversationTypeAgentSession, Title: "Review API", UpdatedAt: at},
		{ID: "b", UserID: "user-a", WorkspaceID: "workspace-a", Type: workspaceagent.ConversationTypeAgentSession, Title: "Build API", ProjectID: "project-a", RunningTurnCount: 1, UpdatedAt: at.Add(time.Minute)},
		{ID: "c", UserID: "user-a", WorkspaceID: "workspace-a", Type: workspaceagent.ConversationTypeAgentSession, Title: "Repair UI", UpdatedAt: at},
		{ID: "assistant", UserID: "user-a", WorkspaceID: "workspace-a", Type: workspaceagent.ConversationTypeAssistantChat, Title: "助手历史", UpdatedAt: at},
		{ID: "other-user", UserID: "user-b", WorkspaceID: "workspace-a", Type: workspaceagent.ConversationTypeAgentSession, Title: "Private user chat", UpdatedAt: at},
		{ID: "other-workspace", UserID: "user-a", WorkspaceID: "workspace-b", Type: workspaceagent.ConversationTypeAgentSession, Title: "Private Workspace chat", UpdatedAt: at},
	}
	for _, value := range values {
		value.MachineID = "private-machine"
		value.CLIProfileID = "private-profile"
		value.ExecutionProfileRevision = "private-revision"
		repository.Conversations[value.ID] = value
	}
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	return service, repository
}

type assistantConversationQueryRuntime struct{ request agentruntime.RuntimeRequest }

func (runtime *assistantConversationQueryRuntime) Run(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	runtime.request = request
	for _, tool := range request.AdditionalTools {
		if tool.Definition().Name == workspaceagent.AssistantConversationsToolName {
			output, err := tool.Execute(ctx, agentruntime.RuntimeToolCall{
				TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: tool.Definition().ProviderName(), Arguments: json.RawMessage(`{}`),
			})
			return agentruntime.RuntimeResult{Text: string(output)}, err
		}
	}
	return agentruntime.RuntimeResult{}, workspaceagent.ErrQueryToolUnavailable
}

func TestAssistantConversationListReachesDurableAssistantRuntime(t *testing.T) {
	service, repository := assistantConversationListFixture(t)
	registration, err := workspaceagent.NewAssistantConversationsListQueryTool(service)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := workspaceagent.NewQueryToolRegistry(registration)
	if err != nil {
		t.Fatal(err)
	}
	authorizer, err := workspaceagent.NewWorkspaceQueryToolAuthorizer(workspaceagent.QueryToolRef{Name: workspaceagent.AssistantConversationsToolName, Version: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: "workspace-a", UserID: "user-a", Text: "看下我当前的会话列表有哪些", IdempotencyKey: "list-conversations",
		PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock, ConversationType: workspaceagent.ConversationTypeAssistantChat,
	})
	if err != nil {
		t.Fatal(err)
	}
	runtime := &assistantConversationQueryRuntime{}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{
		Repository: repository, Runtime: runtime, QueryTools: registry, ToolAuthorizer: authorizer, WorkerID: "list-worker",
		Principals:     workerPrincipalResolver{principal: identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}},
		PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}},
		Models:         workerModelResolver{model: modelconfig.FrozenModel{Protocol: testModelLock.Protocol, BaseURL: testModelLock.BaseURL, APIKey: "test-key", Model: testModelLock.ModelID}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := worker.ProcessOne(t.Context()); err != nil || !processed {
		t.Fatalf("assistant query processing = %v, %v", processed, err)
	}
	detail, err := service.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
	if err != nil || len(detail.Messages) != 2 || detail.Turns[0].Status != workspaceagent.TurnSucceeded || runtime.request.UserMessage != "看下我当前的会话列表有哪些" {
		t.Fatalf("assistant result = %#v, %v", detail, err)
	}
	var result workspaceagent.AssistantConversationList
	if json.Unmarshal([]byte(detail.Messages[1].Text), &result) != nil || result.Count != 3 || result.Conversations[0].ID != "b" {
		t.Fatalf("assistant did not receive real query output: %s", detail.Messages[1].Text)
	}
}

func authorizedAssistantConversationList(t *testing.T, reader workspaceagent.AssistantConversationListReader) agentruntime.RuntimeTool {
	t.Helper()
	registration, err := workspaceagent.NewAssistantConversationsListQueryTool(reader)
	if err != nil {
		t.Fatal(err)
	}
	registry, err := workspaceagent.NewQueryToolRegistry(registration)
	if err != nil {
		t.Fatal(err)
	}
	authorizer, err := workspaceagent.NewWorkspaceQueryToolAuthorizer(workspaceagent.QueryToolRef{Name: workspaceagent.AssistantConversationsToolName, Version: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}})
	queries, err := registry.ResolveForTurn(ctx, authorizer, workspaceagent.QueryToolAuthorizationRequest{TurnID: "turn-a", WorkspaceID: "workspace-a"})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := workspaceagent.ResolveTurnRuntimeTools(workspaceagent.TurnRuntimeTools{QueryTools: queries})
	if err != nil {
		t.Fatal(err)
	}
	return tools[0]
}

func TestAssistantConversationListReadsOwnNavigationWithoutResourceID(t *testing.T) {
	service, _ := assistantConversationListFixture(t)
	tool := authorizedAssistantConversationList(t, service)
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}})
	output, err := tool.Execute(ctx, agentruntime.RuntimeToolCall{TurnID: "turn-a", WorkspaceID: "workspace-a", Name: "workspace_conversations__v1", Arguments: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	var result workspaceagent.AssistantConversationList
	if json.Unmarshal(output, &result) != nil || result.Count != 3 || result.Total != 3 || result.HasMore {
		t.Fatalf("own conversations = %s", output)
	}
	if result.Conversations[0].ID != "b" || result.Conversations[1].ID != "a" || result.Conversations[2].ID != "c" || result.Conversations[0].ProjectID != "project-a" || result.Conversations[0].RunningTurnCount != 1 {
		t.Fatalf("navigation metadata = %#v", result)
	}
	for _, private := range []string{"private", "userId", "workspaceId", "machineId", "cliProfileId", "executionProfileRevision", "messages", "other-"} {
		if strings.Contains(string(output), private) {
			t.Fatalf("non-navigation data leaked: %s", output)
		}
	}
	if !tool.ValidateOutput(mustJSONValue(t, output)) {
		t.Fatalf("invalid output schema: %s", output)
	}
}

func TestAssistantConversationListSearchPaginationAndAssistantHistory(t *testing.T) {
	service, _ := assistantConversationListFixture(t)
	tool := authorizedAssistantConversationList(t, service)
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}})
	for _, test := range []struct {
		name      string
		arguments string
		ids       []string
		total     int
		hasMore   bool
	}{
		{"first page", `{"limit":1}`, []string{"b"}, 3, true},
		{"search and offset", `{"search":" API ","limit":1,"offset":1}`, []string{"a"}, 2, false},
		{"last page", `{"offset":2}`, []string{"c"}, 3, false},
		{"past end", `{"offset":100}`, []string{}, 3, false},
		{"no matches", `{"search":"missing"}`, []string{}, 0, false},
		{"assistant history", `{"type":"assistant_chat"}`, []string{"assistant"}, 1, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			output, err := tool.Execute(ctx, agentruntime.RuntimeToolCall{TurnID: "turn-a", WorkspaceID: "workspace-a", Name: "workspace_conversations__v1", Arguments: json.RawMessage(test.arguments)})
			if err != nil {
				t.Fatal(err)
			}
			var result workspaceagent.AssistantConversationList
			if json.Unmarshal(output, &result) != nil {
				t.Fatalf("invalid output: %s", output)
			}
			ids := make([]string, 0, len(result.Conversations))
			for _, item := range result.Conversations {
				ids = append(ids, item.ID)
			}
			if !reflect.DeepEqual(ids, test.ids) || result.Conversations == nil || result.Count != len(ids) || result.Total != test.total || result.HasMore != test.hasMore || !tool.ValidateOutput(mustJSONValue(t, output)) {
				t.Fatalf("page = %s", output)
			}
		})
	}
}

func TestAssistantConversationListRejectsModelScopeAndInvalidFilters(t *testing.T) {
	calls := 0
	tool := authorizedAssistantConversationList(t, assistantConversationListReaderFunc(func(context.Context, string, string, workspaceagent.ConversationType) ([]workspaceagent.Conversation, error) {
		calls++
		return nil, nil
	}))
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}})
	for _, arguments := range []string{
		`{"workspaceId":"workspace-b"}`, `{"userId":"user-b"}`, `{"projectId":"untrusted"}`,
		`{"type":"unknown"}`, `{"limit":0}`, `{"limit":51}`, `{"offset":-1}`, `{"offset":10001}`,
		`{"search":"` + strings.Repeat("x", 201) + `"}`, `{`,
	} {
		_, err := tool.Execute(ctx, agentruntime.RuntimeToolCall{TurnID: "turn-a", WorkspaceID: "workspace-a", Name: "workspace_conversations__v1", Arguments: json.RawMessage(arguments)})
		if !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
			t.Fatalf("arguments %q accepted: %v", arguments, err)
		}
	}
	for _, revoked := range []context.Context{
		t.Context(),
		identity.WithPrincipal(t.Context(), identity.Principal{WorkspaceIDs: []string{"workspace-a"}}),
		identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-b"}}),
	} {
		_, err := tool.Execute(revoked, agentruntime.RuntimeToolCall{TurnID: "turn-a", WorkspaceID: "workspace-a", Name: "workspace_conversations__v1", Arguments: json.RawMessage(`{}`)})
		if !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
			t.Fatalf("revoked identity accepted: %v", err)
		}
	}
	if calls != 0 {
		t.Fatalf("unauthorized/invalid input reached reader %d times", calls)
	}
}

func TestAssistantConversationListKeepsFailureDistinctFromEmptyResults(t *testing.T) {
	for _, test := range []struct {
		name     string
		values   []workspaceagent.Conversation
		err      error
		want     error
		canceled bool
	}{
		{"dependency failed", nil, errors.New("postgres password=private-secret"), workspaceagent.ErrQueryToolUnavailable, false},
		{"domain forbidden", nil, workspaceagent.ErrForbidden, workspaceagent.ErrQueryToolAuthorization, false},
		{"cross user", []workspaceagent.Conversation{{UserID: "user-b", WorkspaceID: "workspace-a"}}, nil, workspaceagent.ErrQueryToolAuthorization, false},
		{"cross workspace", []workspaceagent.Conversation{{UserID: "user-a", WorkspaceID: "workspace-b"}}, nil, workspaceagent.ErrQueryToolAuthorization, false},
		{"canceled", nil, nil, context.Canceled, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			registration, err := workspaceagent.NewAssistantConversationsListQueryTool(assistantConversationListReaderFunc(func(_ context.Context, user, workspace string, kind workspaceagent.ConversationType) ([]workspaceagent.Conversation, error) {
				if user != "user-a" || workspace != "workspace-a" || kind != workspaceagent.ConversationTypeAgentSession {
					t.Fatalf("reader scope = %q, %q, %q", user, workspace, kind)
				}
				return test.values, test.err
			}))
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}))
			defer cancel()
			if test.canceled {
				cancel()
			}
			output, err := registration.Executor.ExecuteQuery(ctx, workspaceagent.QueryToolCall{TurnID: "turn-a", WorkspaceID: "workspace-a", Name: workspaceagent.AssistantConversationsToolName, Version: "v1", Arguments: json.RawMessage(`{"workspaceId":"workspace-a"}`)})
			if !errors.Is(err, test.want) || output != nil || strings.Contains(err.Error(), "private-secret") {
				t.Fatalf("failure became list or leaked details: %s, %v", output, err)
			}
		})
	}
}

func TestAssistantConversationListExecutorRejectsInvalidBoundArguments(t *testing.T) {
	registration, err := workspaceagent.NewAssistantConversationsListQueryTool(assistantConversationListReaderFunc(func(context.Context, string, string, workspaceagent.ConversationType) ([]workspaceagent.Conversation, error) {
		t.Fatal("invalid bound arguments reached reader")
		return nil, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}})
	for _, arguments := range []string{`{`, `{}`, `{"workspaceId":"workspace-b"}`} {
		_, err := registration.Executor.ExecuteQuery(ctx, workspaceagent.QueryToolCall{WorkspaceID: "workspace-a", Arguments: json.RawMessage(arguments)})
		if !errors.Is(err, workspaceagent.ErrQueryToolAuthorization) {
			t.Fatalf("bound arguments %q = %v", arguments, err)
		}
	}
	for _, arguments := range []string{`{"workspaceId":"workspace-a","type":"invalid"}`, `{"workspaceId":"workspace-a","limit":51}`} {
		_, err := registration.Executor.ExecuteQuery(ctx, workspaceagent.QueryToolCall{WorkspaceID: "workspace-a", Arguments: json.RawMessage(arguments)})
		if !errors.Is(err, workspaceagent.ErrInvalidQueryTool) {
			t.Fatalf("invalid filters %q = %v", arguments, err)
		}
	}
	if _, err := workspaceagent.NewAssistantConversationsListQueryTool(nil); !errors.Is(err, workspaceagent.ErrInvalidQueryTool) {
		t.Fatalf("nil reader = %v", err)
	}
}
