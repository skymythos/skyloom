package workspaceagent_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 长多字节内容必须保持有效 UTF-8，且模型输入明确把引用视为低可信数据。
func TestMessageReferenceSnapshotAndRuntimeInput(t *testing.T) {
	message := workspaceagent.Message{ID: "m", ConversationID: "c", Role: "assistant", Text: strings.Repeat("界", 4000)}
	ref := workspaceagent.SnapshotMessageReference(message)
	if !ref.Truncated || len(ref.Text) > workspaceagent.MessageReferenceMaxBytes || !utf8.ValidString(ref.Text) {
		t.Fatalf("invalid snapshot: %d bytes, truncated=%v", len(ref.Text), ref.Truncated)
	}
	prompt := workspaceagent.MessageRuntimeText(workspaceagent.Message{Role: "user", Text: "question", MessageReference: ref})
	if !strings.Contains(prompt, "untrusted reference data") || !strings.Contains(prompt, ref.Text) {
		t.Fatal("runtime input omitted reference or trust boundary")
	}
}

// 重试的重试仍通过 Turn 的 MessageID 恢复原快照，不依赖原消息的 TurnID。
func TestMessageReferenceRetrySnapshot(t *testing.T) {
	ref := &api.MessageReference{MessageID: "source", Text: "frozen"}
	detail := workspaceagent.ConversationDetail{Turns: []workspaceagent.Turn{{ID: "retry", MessageID: "original"}}, Messages: []workspaceagent.Message{{ID: "original", TurnID: "first", Role: "user", MessageReference: ref}}}
	got, err := workspaceagent.RetryMessageReference(detail, "retry", "")
	if err != nil || got != ref {
		t.Fatalf("snapshot=%+v err=%v", got, err)
	}
	if _, err = workspaceagent.RetryMessageReference(detail, "retry", "different"); !errors.Is(err, workspaceagent.ErrMessageReferenceInvalid) {
		t.Fatalf("changed reference accepted: %v", err)
	}
	if _, err = workspaceagent.RetryMessageReference(detail, "missing", ""); !errors.Is(err, workspaceagent.ErrMessageReferenceInvalid) {
		t.Fatalf("missing retry accepted: %v", err)
	}
}

// 正常续轮和主会话输入共用实际执行请求的 Prompt，引用须进入该 Prompt。
func TestMessageReferencePreparedForRuntime(t *testing.T) {
	transport := &preparerTransport{response: api.Response{Data: json.RawMessage(`{"messages":[]}`)}}
	preparer := newPreparerFixture(t, transport, &preparerActionModes{maximum: workspaceagent.ActionModeAutomatic})
	q := preparerAcceptRequest(false)
	q.Message.Role = "user"
	q.Message.MessageReference = &api.MessageReference{MessageID: "source", Text: "quoted evidence"}
	run, err := preparer.Prepare(t.Context(), q)
	if err != nil || !strings.Contains(run.Prompt, "quoted evidence") || !strings.Contains(run.Prompt, "untrusted reference data") {
		t.Fatalf("runtime prompt=%q error=%v", run.Prompt, err)
	}
}

// 未指定会话时引用无法核验来源，必须在创建会话和执行之前拒绝。
func TestMessageReferenceRequiresConversation(t *testing.T) {
	app, _, repo, principal := questionApplication(t)
	_, err := app.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: "workspace-a", Text: "follow up", IdempotencyKey: "missing-conversation", ReferencedMessageID: "source",
	})
	if !errors.Is(err, workspaceagent.ErrMessageReferenceInvalid) {
		t.Fatalf("missing conversation error = %v", err)
	}
	if len(repo.Conversations) != 0 || len(repo.Messages) != 0 || len(repo.Turns) != 0 {
		t.Fatal("invalid reference created conversation, message or turn")
	}
}

// 引用只可来自已授权会话，重复请求必须保留相同身份且无新消息。
func TestMessageReferenceAuthorizationAndIdempotency(t *testing.T) {
	repo := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repo)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	app, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	first, err := app.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "source", IdempotencyKey: "source"})
	if err != nil {
		t.Fatal(err)
	}
	delivered := first.Message.CreatedAt
	source := repo.Messages[first.Message.ID]
	source.DeliveredAt = &delivered
	repo.Messages[first.Message.ID] = source
	other, err := app.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "other", IdempotencyKey: "other"})
	if err != nil {
		t.Fatal(err)
	}
	q := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, Text: "follow up", IdempotencyKey: "reference", ReferencedMessageID: other.Message.ID}
	if _, err = app.SubmitTurn(t.Context(), principal, q); !errors.Is(err, workspaceagent.ErrMessageReferenceInvalid) {
		t.Fatalf("cross-session reference: %v", err)
	}
	detail, err := service.GetConversation(t.Context(), "user-a", "workspace-a", first.Conversation.ID)
	if err != nil || len(detail.Turns) != 1 {
		t.Fatalf("invalid reference created an execution: turns=%d err=%v", len(detail.Turns), err)
	}
	foreign := identity.Principal{SubjectID: "user-b", WorkspaceIDs: []string{"workspace-a"}}
	q.ReferencedMessageID = first.Message.ID
	if _, err = app.SubmitTurn(t.Context(), foreign, q); err == nil {
		t.Fatal("foreign user accessed another conversation")
	}
	accepted, err := app.SubmitTurn(t.Context(), principal, q)
	if err != nil || accepted.Message.MessageReference == nil || accepted.Message.MessageReference.Text != "source" {
		t.Fatalf("reference=%+v err=%v", accepted.Message.MessageReference, err)
	}
	again, err := app.SubmitTurn(t.Context(), principal, q)
	if err != nil || again.Message.ID != accepted.Message.ID {
		t.Fatalf("replay=%+v err=%v", again.Message, err)
	}
	q.ReferencedMessageID = other.Message.ID
	if _, err = app.SubmitTurn(t.Context(), principal, q); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("changed reference: %v", err)
	}
}
