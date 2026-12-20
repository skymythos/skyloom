package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type threadOperationRepository struct {
	*chattest.MemoryRepository
	requests []api.Request
	users    []string
	replay   bool
}

func (r *threadOperationRepository) CallProject(_ context.Context, user string, request api.Request) (json.RawMessage, error) {
	r.requests = append(r.requests, request)
	r.users = append(r.users, user)
	if request.Operation == "project.thread.lookup" && !r.replay || request.Operation == "project.thread.resume" {
		return nil, workspaceagent.ErrNotFound
	}
	if request.Operation == "project.get" {
		return json.Marshal(api.Project{ID: request.ProjectID, WorkspaceID: request.WorkspaceID, UserID: user})
	}
	return json.RawMessage(`{}`), nil
}

func TestProjectThreadOperationsUseExplicitOwnerScopedRepository(t *testing.T) {
	repository := &threadOperationRepository{MemoryRepository: chattest.NewMemoryRepository()}
	turns, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: turns})
	principal := iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"workspace"}}
	operations := []string{"project.main.bind", "project.repository.associate", "project.thread.create", "project.thread.list", "project.thread.get", "project.thread.review", "project.thread.cleanup"}
	for _, operation := range operations {
		request := api.Request{Operation: operation, WorkspaceID: "workspace", ProjectID: "project", ConversationID: "thread", IdempotencyKey: "intent", Value: json.RawMessage(`{"expectedRevision":3}`)}
		if _, err = app.ProjectOperation(t.Context(), principal, request); err != nil {
			t.Fatalf("%s: %v", operation, err)
		}
		got := repository.requests[len(repository.requests)-1]
		if got.Operation != operation || got.WorkspaceID != request.WorkspaceID || got.ProjectID != request.ProjectID || got.ConversationID != request.ConversationID || got.IdempotencyKey != request.IdempotencyKey || string(got.Value) != string(request.Value) {
			t.Fatalf("scope %#v", got)
		}
		if repository.users[len(repository.users)-1] != "owner" {
			t.Fatal("用户归属未固定")
		}
	}
	allowedRequests := len(repository.requests)
	for _, operation := range []string{"project.thread.lookup", "project.thread.resume"} {
		if _, err = app.ProjectOperation(t.Context(), principal, api.Request{Operation: operation, WorkspaceID: "workspace"}); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("internal operation exposed: %s %v", operation, err)
		}
	}
	if _, err = app.ProjectOperation(t.Context(), principal, api.Request{Operation: "project.thread.execute-sql", WorkspaceID: "workspace"}); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("unknown operation: %v", err)
	}
	if _, err = app.ProjectOperation(t.Context(), principal, api.Request{Operation: "project.thread.list", WorkspaceID: "other"}); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("workspace: %v", err)
	}
	if _, err = app.ProjectOperation(t.Context(), iam.Principal{WorkspaceIDs: []string{"workspace"}}, api.Request{Operation: "project.thread.list", WorkspaceID: "workspace"}); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("owner: %v", err)
	}
	if allowedRequests != len(operations)+2 || len(repository.requests) != allowedRequests {
		t.Fatal("非法请求进入RPC")
	}
}

func TestThreadCreationReplayDoesNotFallBackAfterReceiverLosesCommand(t *testing.T) {
	repository := &threadOperationRepository{MemoryRepository: chattest.NewMemoryRepository(), replay: true}
	turns, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	app := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: turns, Models: deniedThreadModels{err: workspaceagent.ErrPersonalCredentialUnavailable}})
	principal := iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"workspace"}}
	request := api.Request{
		Operation: "project.thread.create", WorkspaceID: "workspace", ProjectID: "project",
		ConversationID: "thread", IdempotencyKey: "intent", TurnID: "source", ExpectedRevision: 3,
		Value: json.RawMessage(`{"runtimeId":"claude","modelRef":{"gatewayId":"personal","model":"selected"}}`),
	}
	if _, err = app.ProjectOperation(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("missing receiver command hidden: %v", err)
	}
	if len(repository.requests) != 2 || repository.requests[0].Operation != "project.thread.lookup" || repository.requests[1].Operation != "project.thread.resume" {
		t.Fatalf("replay fell back to create: %+v", repository.requests)
	}
	got := repository.requests[1]
	if got.IdempotencyKey != request.IdempotencyKey || got.ConversationID != request.ConversationID || got.ProjectID != request.ProjectID || got.TurnID != request.TurnID || got.ExpectedRevision != request.ExpectedRevision || string(got.Value) != string(request.Value) {
		t.Fatalf("replay changed original intent: %+v", got)
	}
}

func TestThreadResourceIdentityHasDistinctScopeAndStableRetries(t *testing.T) {
	id := workspaceagent.ThreadResourceID("owner", "workspace", "project", "intent")
	if id != workspaceagent.ThreadResourceID("owner", "workspace", "project", "intent") {
		t.Fatal("同一意图身份漂移")
	}
	for _, other := range []string{
		workspaceagent.ThreadResourceID("other", "workspace", "project", "intent"),
		workspaceagent.ThreadResourceID("owner", "other", "project", "intent"),
		workspaceagent.ThreadResourceID("owner", "workspace", "other", "intent"),
		workspaceagent.ThreadResourceID("owner", "workspace", "project", "other"),
		workspaceagent.ProjectResourceID("owner", "workspace", "project", "intent"),
	} {
		if id == other {
			t.Fatal("身份域冲突")
		}
	}
}

func TestLocalConversationProjectionPreservesThreadIdentity(t *testing.T) {
	source := api.Conversation{ID: "thread", UserID: "owner", WorkspaceID: "workspace", ProjectID: "project", ThreadID: "thread", ParentConversationID: "main", Type: "agent_session"}
	var conversation workspaceagent.Conversation
	if err := workspaceagent.ConvertLocal(source, &conversation); err != nil {
		t.Fatal(err)
	}
	if conversation.ThreadID != source.ThreadID || conversation.ProjectID != source.ProjectID || conversation.ParentConversationID != source.ParentConversationID {
		t.Fatalf("conversation %#v", conversation)
	}
	var restored api.Conversation
	if err := workspaceagent.ConvertLocal(conversation, &restored); err != nil {
		t.Fatal(err)
	}
	if restored.ThreadID != source.ThreadID || restored.ProjectID != source.ProjectID || restored.ParentConversationID != source.ParentConversationID {
		t.Fatalf("restored %#v", restored)
	}
}

// Runner 读取投影跨 JSON 适配时保留稳定 Thread 身份，不退化成正文推断。
func TestMessageThreadReferencesSurviveLocalConversion(t *testing.T) {
	source := api.Message{ID: "message", ConversationID: "main", Role: "assistant", Text: "已派发", ThreadReferences: []api.MessageThreadReference{{ProjectID: "project", ConversationID: "child", Relation: "dispatch", Title: "检查兼容性"}}}
	var converted workspaceagent.Message
	if err := workspaceagent.ConvertLocal(source, &converted); err != nil {
		t.Fatal(err)
	}
	if len(converted.ThreadReferences) != 1 || converted.ThreadReferences[0].ConversationID != "child" || converted.ThreadReferences[0].ProjectID != "project" || converted.ThreadReferences[0].Relation != "dispatch" || converted.ThreadReferences[0].Title != "检查兼容性" {
		t.Fatalf("references lost=%+v", converted)
	}
}
