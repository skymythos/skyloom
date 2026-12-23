package workspaceagent_test

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

func TestKnowledgeRetrievalRuntimeCannotBypassEvidenceThroughGenericTools(t *testing.T) {
	names := []string{"knowledge_recall", "knowledge_usage_report", "system_skill_read", "skymythos_ui_present", "knowledge_document_get", "knowledge_documents_list", "knowledge_document_save", "platform_operation_invoke", "project_lookup", "lark_cli"}
	var definitions []agentruntime.RuntimeToolDefinition
	for _, name := range names {
		definitions = append(definitions, agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolQuery, Name: name, Version: "v1", Description: "fixture", Timeout: time.Second, MaxOutputBytes: 1024, InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`)})
	}
	tools, err := agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := workspaceagent.FreezeKnowledgeRetrievalScope(nil, retrievalTestMessage("base-a"), workspaceagent.ConversationTypeAssistantChat, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	filtered := workspaceagent.KnowledgeRetrievalRuntimeTools(workspaceagent.Turn{Instructions: snapshot}, tools)
	var actual []string
	for _, tool := range filtered {
		actual = append(actual, tool.Definition().ProviderName())
	}
	if !reflect.DeepEqual(actual, []string{"knowledge_recall__v1", workspaceagent.KnowledgeUsageReportName, "system_skill_read__v1", "skymythos_ui_present__v1"}) {
		t.Fatalf("test retrieval exposes another data or mutation path: %v", actual)
	}
	workspaceSnapshot, err := workspaceagent.FreezeKnowledgeRetrievalScope(nil, workspaceRetrievalTestMessage("knowledge.search"), workspaceagent.ConversationTypeAssistantChat, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	workspaceFiltered := workspaceagent.KnowledgeRetrievalRuntimeTools(workspaceagent.Turn{Instructions: workspaceSnapshot}, tools)
	var workspaceActual []string
	for _, tool := range workspaceFiltered {
		workspaceActual = append(workspaceActual, tool.Definition().ProviderName())
	}
	if !reflect.DeepEqual(workspaceActual, []string{"knowledge_recall__v1", workspaceagent.KnowledgeUsageReportName, "system_skill_read__v1", "skymythos_ui_present__v1"}) {
		t.Fatalf("workspace-wide retrieval exposes another data or mutation path: %v", workspaceActual)
	}
	if len(workspaceagent.KnowledgeRetrievalRuntimeTools(workspaceagent.Turn{}, tools)) != len(tools) {
		t.Fatal("ordinary Assistant lost existing capabilities")
	}
}
