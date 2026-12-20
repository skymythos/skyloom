package workspaceagent_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

// Assistant 使用 PostgreSQL；新消息、幂等读取与失败重试必须取回相同快照。
func TestPostgresAssistantMessageReference(t *testing.T) {
	repo, _, workspace, user := newPostgresFixture(t, "assistant-reference")
	service, _ := workspaceagent.New(repo)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	app, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	principal := identity.Principal{SubjectID: user, WorkspaceIDs: []string{workspace}}
	first, err := app.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: workspace, Text: "original", IdempotencyKey: "source", ConversationType: workspaceagent.ConversationTypeAssistantChat})
	if err != nil {
		t.Fatal(err)
	}
	failReferenceTurn(t, repo)
	q := workspaceagent.SubmitTurnRequest{WorkspaceID: workspace, ConversationID: first.Conversation.ID, Text: "follow up", IdempotencyKey: "quoted", ConversationType: workspaceagent.ConversationTypeAssistantChat, ReferencedMessageID: first.Message.ID}
	accepted, err := app.SubmitTurn(t.Context(), principal, q)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := app.SubmitTurn(t.Context(), principal, q)
	if err != nil || replayed.Message.ID != accepted.Message.ID || replayed.Message.MessageReference == nil || replayed.Message.MessageReference.Text != "original" {
		t.Fatalf("replay=%+v err=%v", replayed.Message, err)
	}
	failReferenceTurn(t, repo)
	detail, err := service.GetConversation(t.Context(), user, workspace, first.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	message := (&workspaceagent.Worker{}).TurnMessageForTest(detail, accepted.Message.ID)
	if message.MessageReference == nil || !strings.Contains(workspaceagent.MessageRuntimeText(message), "original") {
		t.Fatalf("model input lost reference: %+v", message)
	}
	q.IdempotencyKey, q.RetryTurnID, q.ReferencedMessageID = "retry", accepted.Turn.ID, ""
	retry, err := app.SubmitTurn(t.Context(), principal, q)
	if err != nil || retry.Message.MessageReference == nil || retry.Message.MessageReference.Text != "original" {
		t.Fatalf("retry=%+v err=%v", retry.Message, err)
	}
}

// 数据库可能含合法 JSON 但结构不符的历史值；读取必须返回解码错误而非丢失引用。
func TestPostgresMessageReferenceRejectsInvalidSnapshot(t *testing.T) {
	repo, pool, workspace, user := newPostgresFixture(t, "invalid-reference")
	service, _ := workspaceagent.New(repo)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: workspace, UserID: user, ConversationType: workspaceagent.ConversationTypeAssistantChat,
		Text: "source", IdempotencyKey: "invalid-snapshot", PersonalMemorySnapshotID: "snapshot",
		PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `UPDATE workspace_chat_messages SET message_reference='"invalid"'::jsonb WHERE id=$1`, accepted.Message.ID); err != nil {
		t.Fatal(err)
	}
	_, err = service.GetConversation(t.Context(), user, workspace, accepted.Conversation.ID)
	if _, ok := errors.AsType[*json.UnmarshalTypeError](err); !ok {
		t.Fatalf("malformed reference was not reported: %v", err)
	}
}

func failReferenceTurn(t *testing.T, repo *workspaceagent.PostgresRepository) {
	t.Helper()
	lease, err := repo.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	lease, _, err = repo.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = repo.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Fail, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed}, FailureCode: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
}
