package workspaceagent_test

import (
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

func TestAssistantPageContextPersistsButDoesNotBecomeConversationTitle(t *testing.T) {
	for _, body := range []string{`{"association":"none"}`, `{"title":"任务详情","page":{"pageId":"tasks.detail","resources":[{"kind":"task","id":"task-a"}]}}`} {
		t.Run(body, func(t *testing.T) {
			service, _ := workspaceagent.New(chattest.NewMemoryRepository())
			text := "这个页面怎么用？" + workspaceagent.AssistantPageContextStart + body + workspaceagent.AssistantPageContextEnd
			accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: text, IdempotencyKey: "page-context", ConversationType: workspaceagent.ConversationTypeAssistantChat, PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
			if err != nil {
				t.Fatal(err)
			}
			if accepted.Conversation.Title != "这个页面怎么用？" || accepted.Message.Text != text {
				t.Fatalf("title=%q persisted text=%q", accepted.Conversation.Title, accepted.Message.Text)
			}
		})
	}
}

func TestAssistantPageContextMalformedSuffixRemainsUserText(t *testing.T) {
	for _, text := range []string{"普通问题", "问题" + workspaceagent.AssistantPageContextStart + "{broken}" + workspaceagent.AssistantPageContextEnd, "问题" + workspaceagent.AssistantPageContextStart + "{}" + workspaceagent.AssistantPageContextEnd} {
		if got := workspaceagent.AssistantMessageBody(text); got != text {
			t.Fatalf("assistantMessageBody(%q)=%q", text, got)
		}
		if got := workspaceagent.VisibleMessageBody(text); got != text {
			t.Fatalf("VisibleMessageBody(%q)=%q", text, got)
		}
	}
}

func TestSubmitTurnStripsPageContextForMemoryRecallAndBindsPreparedConversation(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	memory := &fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}}
	contexts, _ := workspaceagent.NewContextAssembler(memory)
	application, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	_ = application.SetConversationWorkspace(&fakeConversationWorkspace{})
	_ = application.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	text := "创建一个 skills 领域的员工吧" + workspaceagent.AssistantPageContextStart + `{"title":"创建员工","page":{"pageId":"employees.create","resources":[]}}` + workspaceagent.AssistantPageContextEnd

	accepted, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: "workspace-a", Text: text, IdempotencyKey: "prepared-recall", ConversationType: workspaceagent.ConversationTypeAgentSession,
	})
	if err != nil {
		t.Fatal(err)
	}
	if memory.request.Query != "创建一个 skills 领域的员工吧" {
		t.Fatalf("recall query kept raw context: %q", memory.request.Query)
	}
	if memory.request.Scope != personalmemory.ScopeConversation || memory.request.ScopeID == "" || memory.request.ScopeID != accepted.Conversation.ID {
		t.Fatalf("prepared recall scope = (%q, %q), want (%q, %q)", memory.request.Scope, memory.request.ScopeID, personalmemory.ScopeConversation, accepted.Conversation.ID)
	}
	if accepted.Message.Text != text {
		t.Fatalf("persisted message lost raw context: %q", accepted.Message.Text)
	}
}
