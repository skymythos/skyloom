package workspaceagent_test

import (
	"encoding/json"
	"errors"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	"strings"
	"testing"
	"time"
)

func retrievalTestMessage(base string) string {
	raw, _ := json.Marshal(map[string]any{"feature": "knowledge", "page": map[string]any{
		"resources": []map[string]string{{"kind": "knowledge_base", "id": base}},
		"view":      map[string]string{"operation": "retrieval_test"},
	}})
	return "查询权限边界" + workspaceagent.AssistantPageContextStart + string(raw) + workspaceagent.AssistantPageContextEnd
}

func TestKnowledgeRetrievalScopeFreezesWithAcceptedTurn(t *testing.T) {
	service, _ := workspaceagent.New(chattest.NewMemoryRepository())
	original := &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{{Kind: "personal", Content: "已有指令", Enabled: true}}}
	request := workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: retrievalTestMessage("base-a"),
		ConversationType: workspaceagent.ConversationTypeAssistantChat, IdempotencyKey: "scoped", Model: testModelLock,
		PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Instructions: original}
	first, err := service.StartTurn(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if workspaceagent.KnowledgeRetrievalBase(first.Turn) != "base-a" || len(original.Sources) != 1 {
		t.Fatalf("scope missing or caller mutated: %+v", first.Turn.Instructions)
	}
	first.Turn.Instructions.Sources[1].ID = "base-b"
	retry, err := service.StartTurn(t.Context(), request)
	if err != nil || retry.Turn.ID != first.Turn.ID || workspaceagent.KnowledgeRetrievalBase(retry.Turn) != "base-a" {
		t.Fatalf("retry lost frozen scope: %+v, %v", retry.Turn, err)
	}
	bound := workspaceagent.QueryAuthorizationForTurn(retry.Turn, workspaceagent.ConversationTypeAssistantChat)
	if bound.ConversationID != first.Conversation.ID || bound.KnowledgeBaseID != "base-a" || bound.ExecutionKind != "assistant_chat" {
		t.Fatalf("query lost accepted binding: %+v", bound)
	}
}

func workspaceRetrievalTestMessage(pageID string) string {
	raw, _ := json.Marshal(map[string]any{"feature": "knowledge", "page": map[string]any{
		"pageId":    pageID,
		"resources": []map[string]string{},
		"view":      map[string]string{"operation": "retrieval_test"},
	}})
	return "查询权限边界" + workspaceagent.AssistantPageContextStart + string(raw) + workspaceagent.AssistantPageContextEnd
}

func TestKnowledgeRetrievalScopeFreezesWorkspaceWide(t *testing.T) {
	service, _ := workspaceagent.New(chattest.NewMemoryRepository())
	for _, pageID := range []string{"knowledge.search", "knowledge.home"} {
		request := workspaceagent.StartTurnRequest{
			WorkspaceID: "workspace-a", UserID: "user-a", Text: workspaceRetrievalTestMessage(pageID),
			ConversationType: workspaceagent.ConversationTypeAssistantChat, IdempotencyKey: "workspace-" + pageID, Model: testModelLock,
			PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256,
		}
		first, err := service.StartTurn(t.Context(), request)
		if err != nil {
			t.Fatal(err)
		}
		if !workspaceagent.HasKnowledgeRetrievalScope(first.Turn) || workspaceagent.KnowledgeRetrievalBase(first.Turn) != "" || workspaceagent.KnowledgeRetrievalScopeID(first.Turn) != workspaceagent.WorkspaceWideRetrievalScopeID {
			t.Fatalf("workspace scope missing for %s: %+v", pageID, first.Turn.Instructions)
		}
		scopeContent := first.Turn.Instructions.Sources[len(first.Turn.Instructions.Sources)-1].Content
		if !strings.Contains(scopeContent, "省略 knowledgeBaseId") || !strings.Contains(scopeContent, "真实知识库 ID") {
			t.Fatalf("expected explicit workspace-wide recall instruction, got %q", scopeContent)
		}
		retry, err := service.StartTurn(t.Context(), request)
		if err != nil || retry.Turn.ID != first.Turn.ID || !workspaceagent.HasKnowledgeRetrievalScope(retry.Turn) || workspaceagent.KnowledgeRetrievalBase(retry.Turn) != "" {
			t.Fatalf("retry lost workspace retrieval scope for %s: %+v, %v", pageID, retry.Turn, err)
		}
		bound := workspaceagent.QueryAuthorizationForTurn(retry.Turn, workspaceagent.ConversationTypeAssistantChat)
		if bound.ConversationID != first.Conversation.ID || bound.KnowledgeBaseID != "" || bound.ExecutionKind != "assistant_chat" {
			t.Fatalf("workspace retrieval query binding mismatch: %+v", bound)
		}
	}
}

func TestKnowledgeRetrievalScopeRejectsAmbiguousResources(t *testing.T) {
	for _, text := range []string{
		retrievalTestMessage("../base"),
		"查询" + workspaceagent.AssistantPageContextStart + `{"feature":"knowledge","page":{"view":{"operation":"retrieval_test"},"resources":[]}}` + workspaceagent.AssistantPageContextEnd,
		"查询" + workspaceagent.AssistantPageContextStart + `{"feature":"knowledge","page":{"pageId":"tasks.list","view":{"operation":"retrieval_test"},"resources":[]}}` + workspaceagent.AssistantPageContextEnd,
		"查询" + workspaceagent.AssistantPageContextStart + `{"feature":"knowledge","page":{"view":{"operation":"retrieval_test"},"resources":[{"kind":"task","id":"a"}]}}` + workspaceagent.AssistantPageContextEnd,
	} {
		if _, err := workspaceagent.FreezeKnowledgeRetrievalScope(nil, text, workspaceagent.ConversationTypeAssistantChat, time.Now()); !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("invalid resource scope accepted: %q, %v", text, err)
		}
	}
	for _, text := range []string{"普通问题", "问题" + workspaceagent.AssistantPageContextStart + `{"association":"none"}` + workspaceagent.AssistantPageContextEnd} {
		snapshot, err := workspaceagent.FreezeKnowledgeRetrievalScope(nil, text, workspaceagent.ConversationTypeAssistantChat, time.Now())
		if err != nil || snapshot != nil {
			t.Fatalf("detached message gained scope: %+v, %v", snapshot, err)
		}
	}
	if snapshot, err := workspaceagent.FreezeKnowledgeRetrievalScope(nil, retrievalTestMessage("base-a"), workspaceagent.ConversationTypeAgentSession, time.Now()); err != nil || snapshot != nil {
		t.Fatal("native user text was interpreted as Assistant scope")
	}
}

func TestQueryExecutionCannotReplaceFrozenConversationOrKnowledgeScope(t *testing.T) {
	executor := &recordingQueryExecutor{}
	registry, err := workspaceagent.NewQueryToolRegistry(workspaceagent.QueryToolRegistration{Definition: workspaceagent.QueryToolDefinition{
		Name: "read", Version: "v1", Description: "Read scoped evidence", Timeout: time.Second, MaxOutputBytes: 1024,
		InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`),
	}, Executor: executor})
	if err != nil {
		t.Fatal(err)
	}
	binding := workspaceagent.QueryToolAuthorizationRequest{TurnID: "turn-a", WorkspaceID: "workspace-a", ConversationID: "conversation-a", KnowledgeBaseID: "base-a", ExecutionKind: "assistant_chat"}
	tools, err := registry.ResolveForTurn(t.Context(), &fixedQueryAuthorizer{refs: []workspaceagent.QueryToolRef{{Name: "read", Version: "v1"}}}, binding)
	if err != nil {
		t.Fatal(err)
	}
	call := workspaceagent.QueryToolCall{TurnID: "turn-a", WorkspaceID: "workspace-a", Name: "read", Version: "v1", ConversationID: "forged", KnowledgeBaseID: "base-b", Arguments: json.RawMessage(`{"workspaceId":"workspace-a"}`)}
	if _, err = tools[0].ExecuteQuery(t.Context(), call); err != nil {
		t.Fatal(err)
	}
	if len(executor.calls) != 1 || executor.calls[0].KnowledgeBaseID != "base-a" || executor.calls[0].ConversationID != "conversation-a" || executor.calls[0].ExecutionKind != "assistant_chat" {
		t.Fatalf("executor accepted caller scope: %+v", executor.calls)
	}
	call.TurnID = "turn-b"
	if _, err = tools[0].ExecuteQuery(t.Context(), call); !errors.Is(err, workspaceagent.ErrQueryToolAuthorization) || len(executor.calls) != 1 {
		t.Fatalf("cached tool crossed Turn: %v", err)
	}
}
