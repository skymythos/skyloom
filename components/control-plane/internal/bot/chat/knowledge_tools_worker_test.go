package workspaceagent_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type knowledgeSavingRuntime struct {
	input  json.RawMessage
	output json.RawMessage
}

func (r *knowledgeSavingRuntime) Run(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	if request.Budget.MaxModelCalls != 16 || !strings.Contains(request.SystemPrompt, "主动沉淀") || !strings.Contains(request.SystemPrompt, "保存即发布") {
		return agentruntime.RuntimeResult{}, fmt.Errorf("知识工具缺少多轮预算或主动保存策略")
	}
	tools, err := agentruntime.ResolveRuntimeTools(request)
	if err != nil {
		return agentruntime.RuntimeResult{}, err
	}
	call := agentruntime.RuntimeToolCall{Name: "knowledge_document_save__v1", WorkspaceID: request.WorkspaceID, TurnID: request.TurnID, Arguments: r.input}
	if r.output, err = localTool(tools, call.Name).Execute(ctx, call); err != nil {
		return agentruntime.RuntimeResult{}, err
	}
	return agentruntime.RuntimeResult{Text: "已保存并提交索引"}, nil
}

func TestKnowledgeWorkerReceivesExecutableToolsAndDefaultInteractiveBudget(t *testing.T) {
	f := newKnowledgeToolsFixture(t)
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "Reader 行拼接异常已经复现并定位为分隔符处理问题，修复后验证结果正常。", IdempotencyKey: "knowledge-runtime", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	// 这里显式模拟模型根据普通对话结论主动选择保存工具，不代表真实模型 E2E。
	runtime := &knowledgeSavingRuntime{input: knowledgeArguments(t, knowledgeSaveInput(f))}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{Repository: repository, Runtime: runtime, Principals: f.principals, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.invalid/v1", Model: "test"}}, KnowledgeTools: &workspaceagent.KnowledgeTools{Service: f.service}, WorkerID: "knowledge", LeaseTTL: time.Minute, RuntimeBudget: agentruntime.RuntimeBudget{MaxToolCalls: 8}})
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := worker.ProcessOne(iam.WithPrincipal(t.Context(), f.principal)); err != nil || !processed {
		t.Fatalf("ProcessOne=%v, %v", processed, err)
	}
	detail, err := service.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
	if err != nil || detail.Turns[0].Status != workspaceagent.TurnSucceeded || f.backend.indexes != 1 {
		t.Fatalf("主动保存轮次失败或未提交索引: %#v, %v indexes=%d", detail, err, f.backend.indexes)
	}
	knowledgeDocument(t, knowledgeOutput(t, runtime.output))
}
