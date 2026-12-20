package workspaceagent_test

import (
	"context"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

// retiredTypeRepository reports every Conversation as the retired agent_cowork
// type, as a row that predates the migration would.
type retiredTypeRepository struct{ *chattest.MemoryRepository }

func (r retiredTypeRepository) GetConversation(ctx context.Context, userID, workspaceID, conversationID string) (workspaceagent.ConversationDetail, error) {
	detail, err := r.MemoryRepository.GetConversation(ctx, userID, workspaceID, conversationID)
	detail.Conversation.Type = "agent_cowork"
	return detail, err
}

// 已退役的会话类型不能退回到助手对话的执行路径：Worker 让 Turn 失败。
func TestWorkerFailsATurnOfARetiredConversationType(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	assistant := &workerRuntime{}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{Repository: retiredTypeRepository{MemoryRepository: repository}, Runtime: assistant, Principals: workerPrincipalResolver{principal: iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses}}, WorkerID: "retired-type"})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ConversationType: workspaceagent.ConversationTypeAssistantChat, Text: "hello", IdempotencyKey: "retired", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = worker.ProcessOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	detail, _ := service.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
	if assistant.request.UserMessage != "" || detail.Turns[0].Status != workspaceagent.TurnFailed || detail.Turns[0].FailureCode != "conversation_type_retired" {
		t.Fatalf("a retired conversation type ran: %+v", detail.Turns)
	}
	if workspaceagent.ValidConversationType("agent_cowork") {
		t.Fatal("agent_cowork is still a valid conversation type")
	}
}

func TestTruncateUTF8KeepsWholeRunes(t *testing.T) {
	for _, tc := range []struct {
		value string
		limit int
		want  string
	}{
		{"short", 10, "short"},
		{"abcdef", 3, "abc"},
		{"一二三", 4, "一"},
		{"一二三", 6, "一二"},
	} {
		if got := workspaceagent.TruncateUTF8(tc.value, tc.limit); got != tc.want {
			t.Fatalf("truncateUTF8(%q, %d) = %q, want %q", tc.value, tc.limit, got, tc.want)
		}
	}
}
