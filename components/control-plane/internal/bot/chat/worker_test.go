package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	observabilityruntest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/observabilityruntest"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

type workerDesignResolver struct{ tools []agentruntime.RuntimeTool }

func (resolver workerDesignResolver) ResolveDesignSession(context.Context, identity.Principal, string, string, string, workspaceagent.DesignSession) (workspaceagent.DesignRuntimeSession, error) {
	return workspaceagent.DesignRuntimeSession{SkillName: "skymythos-flow-design", SkillVersion: "1.0.0", SystemPrompt: "Use the bound tool.", Tools: resolver.tools}, nil
}

type failingAfterDesignToolRuntime struct{}

func (failingAfterDesignToolRuntime) Run(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	tools, err := agentruntime.ResolveRuntimeTools(request)
	if err != nil || len(tools) != 2 {
		return agentruntime.RuntimeResult{}, agentruntime.ErrInvalidRuntimeTool
	}
	if localTool(tools, "skymythos_ui_present__v1").Definition().ProviderName() != "skymythos_ui_present__v1" {
		return agentruntime.RuntimeResult{}, agentruntime.ErrInvalidRuntimeTool
	}
	tool := localTool(tools, "apply_flow__v1")
	definition := tool.Definition()
	if _, err = tool.Execute(ctx, agentruntime.RuntimeToolCall{TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: definition.ProviderName(), Arguments: json.RawMessage(`{}`)}); err != nil {
		return agentruntime.RuntimeResult{}, err
	}
	return agentruntime.RuntimeResult{}, errors.New("provider failed after tool result")
}

type workerPrincipalResolver struct{ principal identity.Principal }

func (r workerPrincipalResolver) ResolveActivePrincipal(context.Context, string) (identity.Principal, error) {
	return r.principal, nil
}

type workerSnapshotReader struct{ snapshot personalmemory.Snapshot }

func (r workerSnapshotReader) GetSnapshot(context.Context, identity.Principal, string) (personalmemory.Snapshot, error) {
	return r.snapshot, nil
}

type workerModelResolver struct{ model modelconfig.FrozenModel }

func (r workerModelResolver) Lock(context.Context) (workspaceagent.ModelLock, error) {
	return testModelLock, nil
}
func (r workerModelResolver) LockDefaultForRuntime(context.Context, string) (workspaceagent.ModelLock, error) {
	return testModelLock, nil
}
func (r workerModelResolver) LockModel(_ context.Context, reference workspaceagent.ModelRef) (workspaceagent.ModelLock, error) {
	lock := testModelLock
	lock.GatewayID, lock.LogicalModel = reference.GatewayID, reference.Model
	return lock, nil
}
func (r workerModelResolver) Resolve(context.Context, workspaceagent.ModelLock) (modelconfig.FrozenModel, error) {
	return r.model, nil
}

var testModelLock = workspaceagent.ModelLock{GatewayID: "gateway-a", GatewayRevision: 1, CredentialRevision: 1, LogicalModel: "coding", ProviderID: "openai", ModelID: "gpt-test", Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.invalid/v1"}

type workerRuntime struct{ request agentruntime.RuntimeRequest }

func (r *workerRuntime) Run(_ context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	r.request = request
	return agentruntime.RuntimeResult{Text: "这是基于冻结上下文的回答。", Usage: agentruntime.Usage{InputTokens: 12, OutputTokens: 8, TotalTokens: 20}, LastInputTokens: 12}, nil
}

type aggregateWorkerRuntime struct{}

func (aggregateWorkerRuntime) Run(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	at := time.Now().UTC()
	request.Observer.ObserveRuntimeCall(ctx, agentruntime.RuntimeCallObservation{Kind: agentruntime.RuntimeCallModel, Phase: agentruntime.RuntimeCallCompleted, CallID: "call1", StartedAt: at, EndedAt: at, ReasoningIncludedInOutput: true, Usage: agentruntime.Usage{InputTokens: 100, OutputTokens: 40, TotalTokens: 147, ReasoningTokens: 25, CacheReadTokens: 12, CacheWriteTokens: 3}})
	request.Observer.ObserveRuntimeCall(ctx, agentruntime.RuntimeCallObservation{Kind: agentruntime.RuntimeCallTool, Phase: agentruntime.RuntimeCallStarted, CallID: "tool1", StartedAt: at})
	return agentruntime.RuntimeResult{Text: "done", Usage: agentruntime.Usage{InputTokens: 100, OutputTokens: 40, TotalTokens: 147, ReasoningTokens: 25, CacheReadTokens: 12, CacheWriteTokens: 3, ModelCalls: 2, ToolCalls: 1}}, nil
}

func TestWorkerPersistsTerminalUsageAndCostWithoutDetailQuery(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	runs := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), time.Now)
	statistics := &statisticsCapture{}
	runs.Facts = statistics
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "run", IdempotencyKey: "aggregate", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	model := modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.invalid/v1", APIKey: "secret", Model: "gpt-test", Pricing: llmcost.Freeze("gateway@1/coding", llmcost.Prices{Input: 1, Output: 2, CacheRead: .5, CacheWrite: 1})}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{Repository: repository, Runtime: aggregateWorkerRuntime{}, Principals: workerPrincipalResolver{principal: identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: model}, ObservabilityRuns: runs, WorkerID: "aggregate-worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if processed, runErr := worker.ProcessOne(t.Context()); runErr != nil || !processed {
		t.Fatalf("ProcessOne=%v,%v", processed, runErr)
	}
	values, err := runs.List(t.Context(), "workspace-a")
	if err != nil || len(values) != 1 {
		t.Fatalf("runs=%+v err=%v", values, err)
	}
	run := values[0]
	if run.TaskID != accepted.Turn.ID || run.Status != "completed" {
		t.Fatalf("run=%+v", run)
	}
	var usage, tools, turns int
	for _, f := range statistics.facts {
		switch f.Kind {
		case "usage":
			usage++
			if f.InputTokens != 85 || f.OutputTokens != 40 || f.UnclassifiedTokens != 7 || f.ReasoningTokens != 25 || f.CacheReadTokens != 12 || f.CacheWriteTokens != 3 || f.CostKnown || f.CostMicros <= 0 {
				t.Fatalf("call fact=%+v", f)
			}
		case "tool":
			tools++
		case "turn":
			turns++
		}
	}
	if usage != 1 || tools != 1 || turns != 1 {
		t.Fatalf("missing facts: %+v", statistics.facts)
	}
}

// historyCaptureRuntime 记录跨越 Worker → Runtime 边界的原始请求，复用真实
// 模型适配器所经过的链路，但不依赖外部 Provider。
type historyCaptureRuntime struct{ requests []agentruntime.RuntimeRequest }

func (r *historyCaptureRuntime) Run(_ context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	r.requests = append(r.requests, request)
	used := 100 + len(request.History)
	if len(r.requests) == 1 {
		used = 9000
	}
	return agentruntime.RuntimeResult{Text: "已回答：" + request.UserMessage, Usage: agentruntime.Usage{InputTokens: used, OutputTokens: 1, TotalTokens: used + 1}, LastInputTokens: used}, nil
}

type retryHistoryRuntime struct{ requests []agentruntime.RuntimeRequest }

func (r *retryHistoryRuntime) Run(_ context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	r.requests = append(r.requests, request)
	if len(r.requests) == 1 {
		return agentruntime.RuntimeResult{}, errors.New("provider failed")
	}
	return agentruntime.RuntimeResult{Text: "answer " + request.UserMessage}, nil
}

func TestWorkerRetryUsesPromptOnceAndSuccessfulRetryEntersLaterHistory(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	runtime := &retryHistoryRuntime{}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{
		Repository: repository, Runtime: runtime,
		Principals:     workerPrincipalResolver{principal: identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}},
		PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}},
		Models:         workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.invalid/v1", APIKey: "secret", Model: "gpt-test"}},
		WorkerID:       "retry-history", LeaseTTL: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	source, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "original", IdempotencyKey: "source", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	if processed, processErr := worker.ProcessOne(t.Context()); processErr != nil || !processed {
		t.Fatalf("source ProcessOne=%v,%v", processed, processErr)
	}
	retry, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: source.Conversation.ID, Text: source.Message.Text, IdempotencyKey: "retry", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, RetryTurnID: source.Turn.ID})
	if err != nil {
		t.Fatal(err)
	}
	if processed, processErr := worker.ProcessOne(t.Context()); processErr != nil || !processed {
		t.Fatalf("retry ProcessOne=%v,%v", processed, processErr)
	}
	if got := runtime.requests[1]; got.UserMessage != "original" || len(got.History) != 0 {
		t.Fatalf("retry runtime request=%#v", got)
	}
	next, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: source.Conversation.ID, Text: "next", IdempotencyKey: "next", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	if processed, processErr := worker.ProcessOne(t.Context()); processErr != nil || !processed {
		t.Fatalf("next ProcessOne=%v,%v", processed, processErr)
	}
	got := runtime.requests[2]
	if got.UserMessage != "next" || len(got.History) != 2 || got.History[0].Role != "user" || got.History[0].Text != "original" || got.History[1].Role != "assistant" || !strings.Contains(got.History[1].Text, "original") {
		t.Fatalf("next runtime request=%#v retry=%#v next=%#v", got, retry, next)
	}
}

type blockingWorkerRuntime struct {
	started  chan struct{}
	canceled chan struct{}
}

func (runtime *blockingWorkerRuntime) Run(ctx context.Context, _ agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	close(runtime.started)
	<-ctx.Done()
	close(runtime.canceled)
	return agentruntime.RuntimeResult{}, ctx.Err()
}

func TestWorkerConsumesFrozenPersonalContextAndProjectsAssistantMessage(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "分析仓库", IdempotencyKey: "submit-1", PersonalMemorySnapshotID: "personal-snapshot-1", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	runtime := &workerRuntime{}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{
		Repository: repository, Runtime: runtime,
		Principals: workerPrincipalResolver{principal: identity.Principal{
			SubjectID: "user-a", DisplayName: "Alice", PlatformRole: identity.PlatformRoleMember,
			WorkspaceIDs: []string{"workspace-a", "workspace-b"},
			Memberships: []identity.Membership{
				{UserID: "user-a", WorkspaceID: "workspace-b", WorkspaceName: "Private", Role: identity.WorkspaceAdmin},
				{UserID: "user-a", WorkspaceID: "workspace-a", WorkspaceName: "Public", Role: identity.WorkspaceMember},
			},
		}},
		PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256, Summary: "Language: Chinese"}},
		Models:         workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.invalid/v1", APIKey: "secret", Model: "gpt-test", Capabilities: modelv1.Capabilities{ContextWindowTokens: 128000, MaxOutputTokens: 8192}}},
		WorkerID:       "worker-a", LeaseTTL: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	processed, err := worker.ProcessOne(t.Context())
	if err != nil || !processed {
		t.Fatalf("ProcessOne() = %v, %v", processed, err)
	}
	if runtime.request.UserMessage != "分析仓库" || runtime.request.PersonalContext != "Language: Chinese" || runtime.request.APIKey != "secret" || runtime.request.MaxOutputTokens != 8192 {
		t.Fatalf("runtime request = %#v", runtime.request)
	}
	for _, expected := range []string{`"userId":"user-a"`, `"displayName":"Alice"`, `"workspaceId":"workspace-a"`, `"workspaceName":"Public"`, `"workspaceRole":"workspace_member"`, `"platformRole":"member"`} {
		if !strings.Contains(runtime.request.TrustedContext, expected) {
			t.Fatalf("TrustedContext = %q, want %s", runtime.request.TrustedContext, expected)
		}
	}
	if strings.Contains(runtime.request.TrustedContext, "workspace-b") || strings.Contains(runtime.request.TrustedContext, "Private") || strings.Contains(runtime.request.TrustedContext, "workspace_admin") {
		t.Fatalf("TrustedContext leaked another Workspace membership: %s", runtime.request.TrustedContext)
	}
	detail, err := service.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
	if err != nil || len(detail.Messages) != 2 || detail.Messages[1].Role != "assistant" || detail.Messages[1].Text != "这是基于冻结上下文的回答。" || detail.Turns[0].Status != workspaceagent.TurnSucceeded {
		t.Fatalf("conversation detail = %#v, %v", detail, err)
	}
	var eventData struct {
		ContextUsage *workspaceagent.ContextUsage `json:"contextUsage"`
	}
	if err = json.Unmarshal(detail.Events[len(detail.Events)-1].Data, &eventData); err != nil || eventData.ContextUsage == nil || eventData.ContextUsage.UsedTokens != 12 || eventData.ContextUsage.CapacityTokens != 128000 || eventData.ContextUsage.Estimated {
		t.Fatalf("context usage = %#v, error = %v", eventData.ContextUsage, err)
	}
}

func TestWorkerCleanContextKeepsDurableTranscriptAndDoesNotReplayPreCleanHistory(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	application := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: service})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	runtime := &historyCaptureRuntime{}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{
		Repository: repository, Runtime: runtime, Principals: workerPrincipalResolver{principal: principal},
		PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}},
		Models:         workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.invalid/v1", APIKey: "secret", Model: "gpt-test", Capabilities: modelv1.Capabilities{ContextWindowTokens: 128000}}},
		WorkerID:       "worker-clean-history", LeaseTTL: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	submitAndProcess := func(conversationID, text, key string) workspaceagent.Acceptance {
		t.Helper()
		accepted, submitErr := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: conversationID, Text: text, IdempotencyKey: key, PersonalMemorySnapshotID: "personal-snapshot-1", PersonalMemorySnapshotSHA256: snapshotSHA256})
		if submitErr != nil {
			t.Fatal(submitErr)
		}
		if processed, processErr := worker.ProcessOne(t.Context()); processErr != nil || !processed {
			t.Fatalf("ProcessOne() = %v, %v", processed, processErr)
		}
		return accepted
	}

	first := submitAndProcess("", "清理前问题", "clean-history-before")
	if len(runtime.requests) != 1 || len(runtime.requests[0].History) != 0 {
		t.Fatalf("first runtime history = %#v", runtime.requests)
	}
	cleaned, err := application.CleanContext(t.Context(), principal, workspaceagent.CleanContextRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, IdempotencyKey: "clean-history"})
	if err != nil || cleaned.Conversation.ContextStartAt == nil {
		t.Fatalf("CleanContext() = %#v, %v", cleaned, err)
	}

	if cleaned.ContextUsage != nil {
		t.Fatalf("clean retained old 9000-token usage: %#v", cleaned.ContextUsage)
	}
	submitAndProcess(first.Conversation.ID, "清理后第一问", "clean-history-after-one")
	postClean, err := application.GetConversation(t.Context(), principal, "workspace-a", first.Conversation.ID)
	if err != nil || postClean.ContextUsage == nil || postClean.ContextUsage.UsedTokens != 100 {
		t.Fatalf("first post-clean usage restored old context: %#v, %v", postClean.ContextUsage, err)
	}
	if got := runtime.requests[1].History; len(got) != 0 {
		t.Fatalf("first post-clean runtime history = %#v, want no pre-clean messages", got)
	}
	submitAndProcess(first.Conversation.ID, "清理后第二问", "clean-history-after-two")
	if got := runtime.requests[2].History; len(got) != 2 || got[0].Text != "清理后第一问" || !strings.Contains(got[1].Text, "清理后第一问") {
		t.Fatalf("second post-clean runtime history = %#v", got)
	}
	fourth := submitAndProcess(first.Conversation.ID, "清理后第三问", "clean-history-after-three")
	if got := runtime.requests[3].History; len(got) != 4 {
		t.Fatalf("later post-clean runtime history length = %d, want 4: %#v", len(got), got)
	} else {
		for _, item := range got {
			if strings.Contains(item.Text, "清理前问题") {
				t.Fatalf("pre-clean content replayed to runtime: %#v", got)
			}
		}
	}

	// 经 Application 再次读取，模拟恢复后的仓库读取：消息仍完整持久化，
	// 边界仍决定模型上下文和 UI 展示的最新 usage。
	reloaded, err := application.GetConversation(t.Context(), principal, "workspace-a", first.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.Messages) != 8 || reloaded.Conversation.ContextStartAt == nil {
		t.Fatalf("durable transcript or reset boundary lost: %#v", reloaded)
	}
	if reloaded.ContextUsage == nil || reloaded.ContextUsage.UsedTokens != 104 {
		t.Fatalf("context usage regressed to a pre-clean turn: %#v", reloaded.ContextUsage)
	}
	if history, historyErr := workspaceagent.ContextMessages(reloaded, fourth.Message.ID, false); historyErr != nil || len(history) != 4 {
		t.Fatalf("reloaded context boundary = %#v, %v", history, historyErr)
	}
}

func TestWorkerCancelsProviderCallAfterDurableTurnCancel(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "长查询", IdempotencyKey: "cancel-runtime", PersonalMemorySnapshotID: "personal-snapshot-1", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	runtime := &blockingWorkerRuntime{started: make(chan struct{}), canceled: make(chan struct{})}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{Repository: repository, Runtime: runtime, Principals: workerPrincipalResolver{principal: identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.invalid/v1", APIKey: "secret", Model: "gpt-test"}}, WorkerID: "worker-cancel", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { _, processErr := worker.ProcessOne(t.Context()); finished <- processErr }()
	select {
	case <-runtime.started:
	case <-time.After(time.Second):
		t.Fatal("runtime did not start")
	}
	detail, err := service.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	running := detail.Turns[0]
	if _, _, err = service.CancelTurn(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID, accepted.Turn.ID, running.Revision); err != nil {
		t.Fatal(err)
	}
	select {
	case <-runtime.canceled:
	case <-time.After(time.Second):
		t.Fatal("provider context was not canceled")
	}
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("worker did not finish after cancel")
	}
}

func TestWorkerUsesAdvancedDesignLeaseWhenRuntimeFailsAfterCheckpoint(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "rename", IdempotencyKey: "design-worker-fail", PersonalMemorySnapshotID: "personal-snapshot-1", PersonalMemorySnapshotSHA256: snapshotSHA256, DesignSession: &workspaceagent.DesignSession{ID: "session-a", AssetKind: workspaceagent.DesignAssetFlow, AssetName: "delivery", BaseRevision: 1}})
	if err != nil {
		t.Fatal(err)
	}
	definition := agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolCommand, Name: "apply_flow", Version: "v1", Description: "Apply bound Flow change.", InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object","required":["status","assetKind","assetName"],"properties":{"status":{"type":"string"},"assetKind":{"type":"string"},"assetName":{"type":"string"}},"additionalProperties":false}`), Timeout: time.Second, MaxOutputBytes: 4096}
	tools, _ := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{definition}, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{"status":"applied","assetKind":"flow","assetName":"delivery"}`), nil
	}))
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{Repository: repository, Runtime: failingAfterDesignToolRuntime{}, Principals: workerPrincipalResolver{principal: identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.invalid/v1", APIKey: "secret", Model: "gpt-test"}}, DesignTools: workerDesignResolver{tools: tools}, WorkerID: "worker-design-fail", LeaseTTL: time.Minute, RuntimeBudget: agentruntime.RuntimeBudget{Timeout: time.Minute, MaxModelCalls: 2, MaxToolCalls: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if processed, processErr := worker.ProcessOne(t.Context()); processErr != nil || !processed {
		t.Fatalf("ProcessOne() = %v, %v", processed, processErr)
	}
	detail, err := service.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
	if err != nil || detail.Turns[0].Status != workspaceagent.TurnFailed {
		t.Fatalf("detail = %#v, %v", detail, err)
	}
	if len(detail.Events) != 4 || detail.Events[2].Type != workspaceagent.EventDesignChangeApplied || detail.Events[3].Type != workspaceagent.EventTurnFailed {
		t.Fatalf("events = %#v", detail.Events)
	}
}
