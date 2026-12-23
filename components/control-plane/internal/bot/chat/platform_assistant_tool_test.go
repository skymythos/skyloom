package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime/platformmcp"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestPlatformAssistantToolRejectsIdentityOverridesAndRequiresDurableStart(t *testing.T) {
	f := newAssistantDelegationFixture(t)
	tool, request := f.tool(t), f.request()
	call := agentruntime.RuntimeToolCall{TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: workspaceagent.PlatformAssistantDelegateToolName}
	ctx := identity.WithPrincipal(t.Context(), f.principal)
	for _, input := range []string{
		`{"question":"分析","userId":"user-b"}`,
		`{"question":"分析","conversationId":"another"}`,
		`{"question":"分析","workspaceId":"workspace-b"}`,
		`{"question":"分析","command":"kubectl exec"}`,
		`{"question":"分析","target":{"kind":"flow","id":"flow-a","workNodeId":"node-a"}}`,
		`{"question":"分析","target":{"kind":"task","id":"task-a","attempt":4}}`,
		`{"question":"   "}`,
	} {
		call.Arguments = json.RawMessage(input)
		if _, err := tool.Execute(ctx, call); err == nil {
			t.Fatalf("invalid input accepted: %s", input)
		}
	}
	call.Arguments = json.RawMessage(`{"question":"分析"}`)
	// MCP 外层会重新注入平台身份；直接调用委托边界时仍必须拒绝缺失身份。
	if _, _, err := workspaceagent.NewAssistantDelegationRequest(t.Context(), f.tracker.CurrentLeaseForTest().Turn, call); err == nil {
		t.Fatal("missing principal accepted")
	}
	call.TurnID = "another-turn"
	if _, err := tool.Execute(ctx, call); err == nil {
		t.Fatal("different parent Turn accepted")
	}
	if tools, err := f.worker.PlatformAssistantToolsForTest(f.tracker.CurrentLeaseForTest().Turn, nil); err == nil || len(tools) != 0 {
		t.Fatal("delegation advertised without receipt persistence")
	}
	runtime := &sidecarRuntime{}
	f.app.SidecarForTest().Runtime = runtime
	var writes int
	record := func(context.Context, workspaceagent.Event) error { writes++; return errors.New("store unavailable") }
	tools, _ := f.worker.PlatformAssistantToolsForTest(f.tracker.CurrentLeaseForTest().Turn, record)
	call.TurnID = request.TurnID
	if _, err := tools[0].Execute(ctx, call); err == nil || writes != 1 || runtime.request.TurnID != "" {
		t.Fatal("model started before durable running receipt")
	}
	writes = 0
	record = func(context.Context, workspaceagent.Event) error {
		writes++
		if writes == 2 {
			return errors.New("completion receipt unavailable")
		}
		return nil
	}
	tools, _ = f.worker.PlatformAssistantToolsForTest(f.tracker.CurrentLeaseForTest().Turn, record)
	if output, err := tools[0].Execute(ctx, call); err == nil || len(output) != 0 || writes != 2 || runtime.request.TurnID == "" {
		t.Fatal("unpersisted report was reported as successful")
	}
}

func TestPlatformAssistantLocalNativeAndCoworkExposeOnlyDelegation(t *testing.T) {
	f := newAssistantDelegationFixture(t)
	f.worker.ConfigPtrForTest().Repository = &localEventRepository{Repository: f.repository}
	bridge := &localCapabilityBridge{}
	f.worker.ConfigPtrForTest().SessionCapabilities = bridge
	turn := f.tracker.CurrentLeaseForTest().Turn
	_, prompt, closeBridge, err := f.worker.LocalCapabilities(t.Context(), f.principal, agentbotv1.RunRequest{WorkspaceID: turn.WorkspaceID, ConversationID: turn.ConversationID, TurnID: turn.ID}, api.Accept{})
	if err != nil {
		t.Fatal(err)
	}
	defer closeBridge()
	if !strings.Contains(prompt, "platform_assistant_delegate") || localTool(bridge.tools, workspaceagent.PlatformAssistantDelegateToolName).Definition().Name == "" {
		t.Fatal("local native omitted delegation")
	}
	for _, tool := range bridge.tools {
		if tool.Definition().Name == workspaceagent.AssistantTaskLogsToolName || tool.Definition().Name == workspaceagent.AssistantPageResourceToolName {
			t.Fatal("local native received diagnostic tools")
		}
	}
	tool := localTool(bridge.tools, workspaceagent.PlatformAssistantDelegateToolName)
	if _, err := tool.Execute(identity.WithPrincipal(t.Context(), f.principal), agentruntime.RuntimeToolCall{TurnID: turn.ID, WorkspaceID: turn.WorkspaceID, Name: workspaceagent.PlatformAssistantDelegateToolName, Arguments: json.RawMessage(`{"question":"分析 task-a"}`)}); err != nil {
		t.Fatal(err)
	}
	tools, _, err := f.worker.SessionToolsForTest(identity.WithPrincipal(t.Context(), f.principal), f.principal, f.tracker, workspaceagent.DevelopmentToolProfile)
	tools = businessTools(t, tools)
	if err != nil || len(tools) != 1 || tools[0].Definition().ProviderName() != workspaceagent.PlatformAssistantDelegateToolName {
		t.Fatalf("development capabilities=%#v, %v", tools, err)
	}
}

// 完整 Worker 回退执行证明父 Bot 调用委托后，最终 Turn 与回执使用同一更新后的 lease。
func TestPlatformAssistantWorkerFallbackPersistsDelegationAndCompletesTurn(t *testing.T) {
	f := newAssistantDelegationFixture(t)
	lease := f.tracker.CurrentLeaseForTest()
	_, _, err := f.repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "setup-answer", Role: "assistant", Text: "setup", ConversationID: lease.Turn.ConversationID, TurnID: lease.Turn.ID}})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := f.service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: lease.Turn.ConversationID, Text: "分析 task-a", IdempotencyKey: "fallback", Model: testModelLock, PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	config := f.worker.ConfigForTest()
	config.Models = f.app.ModelsForTest()
	config.PersonalMemory = workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}
	config.WorkerID, config.LeaseTTL = "fallback-worker", time.Minute
	config.Runtime = assistantDelegationRuntimeFunc(func(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		if len(businessTools(t, request.AdditionalTools)) != 1 || localTool(request.AdditionalTools, workspaceagent.PlatformAssistantDelegateToolName).Definition().ProviderName() != workspaceagent.PlatformAssistantDelegateToolName {
			t.Fatal("fallback Bot received direct diagnostics")
		}
		output, err := localTool(request.AdditionalTools, workspaceagent.PlatformAssistantDelegateToolName).Execute(ctx, agentruntime.RuntimeToolCall{TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: workspaceagent.PlatformAssistantDelegateToolName, Arguments: json.RawMessage(`{"question":"分析 task-a","target":{"kind":"task","id":"task-a"}}`)})
		return agentruntime.RuntimeResult{Text: string(output)}, err
	})
	worker, err := workspaceagent.NewWorker(config)
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := worker.ProcessOne(t.Context()); !processed || err != nil {
		t.Fatalf("fallback ProcessOne=%v, %v", processed, err)
	}
	detail, _ := f.service.GetConversation(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
	if detail.Turns[len(detail.Turns)-1].Status != workspaceagent.TurnSucceeded || len(workspaceagent.AssistantDelegationReceipts(detail, accepted.Turn.ID)) != 1 {
		t.Fatalf("fallback completion=%#v", detail.Turns)
	}
}

func TestPlatformAssistantHistoryHonorsResetAndExcludesFutureTurns(t *testing.T) {
	f := newAssistantDelegationFixture(t)
	request := f.request()
	parent := request.Receipt
	parent.Status, parent.Report = "completed", "先前助手诊断"
	data, _ := json.Marshal(parent)
	detail := workspaceagent.ConversationDetail{Turns: []workspaceagent.Turn{{ID: "old-turn"}, {ID: request.TurnID}, {ID: "future-turn"}}, Events: []workspaceagent.Event{{Type: workspaceagent.EventType(agentbotv1.PlatformAssistantDelegationEventType), TurnID: "future-turn", Data: data}}}
	request.Receipt.DelegationID, request.Receipt.ParentDelegationID = "followup", parent.DelegationID
	if _, _, err := workspaceagent.AssistantDelegationHistory(detail, request); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("future receipt replayed: %v", err)
	}
	detail.Events[0].TurnID = "old-turn"
	reset := time.Now()
	detail.Conversation.ContextStartAt = &reset
	if _, _, err := workspaceagent.AssistantDelegationHistory(detail, request); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("receipt before context reset replayed: %v", err)
	}
	detail.Conversation.ContextStartAt = nil
	if receipt, history, err := workspaceagent.AssistantDelegationHistory(detail, request); err != nil || receipt.Target.ID != "task-a" || len(history) != 2 {
		t.Fatalf("available receipt: %#v, %v", receipt, err)
	}
}

func TestPlatformAssistantFailuresAreSafeAndDiagnosable(t *testing.T) {
	for _, err := range []error{context.DeadlineExceeded, workspaceagent.ErrForbidden, workspaceagent.ErrNotFound, workspaceagent.ErrConflict, workspaceagent.ErrCapabilityUnavailable, workspaceagent.ErrQueryToolUnavailable, errors.New("private backend error")} {
		if text := workspaceagent.AssistantDelegationFailure(err); text == "" || strings.Contains(text, "private") {
			t.Fatalf("unsafe failure=%q", text)
		}
	}
	f := newAssistantDelegationFixture(t)
	for _, result := range []agentruntime.RuntimeResult{{}, {Text: strings.Repeat("x", 25<<10)}} {
		f.app.SidecarForTest().Runtime = assistantDelegationRuntimeFunc(func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
			return result, nil
		})
		if _, err := f.app.DelegatePlatformAssistant(t.Context(), f.principal, f.request()); !errors.Is(err, workspaceagent.ErrRuntimeFailed) {
			t.Fatalf("invalid report: %v", err)
		}
	}
	f.app.SidecarForTest().QueryTools = nil
	if _, err := f.app.DelegatePlatformAssistant(t.Context(), f.principal, f.request()); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("missing evidence capabilities: %v", err)
	}
}

// 通过官方 MCP 的真实内存传输验证 Schema、绑定参数、回执与追问，不访问外部模型。
func TestPlatformAssistantMCPBridgeProducesResumableReceipt(t *testing.T) {
	f := newAssistantDelegationFixture(t)
	turn := f.tracker.CurrentLeaseForTest().Turn
	ctx := identity.WithPrincipal(t.Context(), f.principal)
	session, err := platformmcp.NewSession(ctx, turn.ID, turn.WorkspaceID, []agentruntime.RuntimeTool{f.tool(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := session.Close(); err != nil {
			t.Error(err)
		}
	})
	output, err := session.CallTool(ctx, workspaceagent.PlatformAssistantDelegateToolName, json.RawMessage(`{"question":"分析 task-a","target":{"kind":"task","id":"task-a"}}`))
	if err != nil {
		t.Fatal(err)
	}
	var first agentbotv1.PlatformAssistantReceipt
	if err := json.Unmarshal(output, &first); err != nil || first.Status != "completed" {
		t.Fatalf("MCP receipt=%s, %v", output, err)
	}
	output, err = session.CallTool(ctx, workspaceagent.PlatformAssistantDelegateToolName, json.RawMessage(`{"question":"继续分析","delegationId":"`+first.DelegationID+`"}`))
	if err != nil || !strings.Contains(string(output), first.DelegationID) {
		t.Fatalf("MCP followup=%s, %v", output, err)
	}
	if _, err := session.CallTool(ctx, workspaceagent.PlatformAssistantDelegateToolName, json.RawMessage(`{"question":"分析","workspaceId":"foreign"}`)); err == nil {
		t.Fatal("MCP accepted workspace override")
	}
}

func TestPlatformAssistantToolNormalizesProjectThreadAndEmptyResponsesInputs(t *testing.T) {
	f := newAssistantDelegationFixture(t)
	var seenKind string
	f.app.SidecarForTest().Runtime = assistantDelegationRuntimeFunc(func(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		if len(request.AdditionalTools) > 0 {
			call := agentruntime.RuntimeToolCall{TurnID: request.TurnID, WorkspaceID: request.WorkspaceID, Name: workspaceagent.AssistantPageResourceToolName + "__v1", Arguments: json.RawMessage(`{"kind":"thread","id":"thread-a"}`)}
			if _, err := localTool(request.AdditionalTools, call.Name).Execute(ctx, call); err != nil {
				return agentruntime.RuntimeResult{}, err
			}
		}
		return agentruntime.RuntimeResult{Text: "已完成诊断"}, nil
	})
	turn := f.tracker.CurrentLeaseForTest().Turn
	ctx := identity.WithPrincipal(t.Context(), f.principal)
	session, err := platformmcp.NewSession(ctx, turn.ID, turn.WorkspaceID, []agentruntime.RuntimeTool{f.tool(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })

	out, err := session.CallTool(ctx, workspaceagent.PlatformAssistantDelegateToolName, json.RawMessage(`{"question":"检查 Thread 交付","delegationId":"","target":{"kind":"project_thread","id":"thread-a"}}`))
	if err != nil {
		t.Fatalf("project_thread target failed: %v", err)
	}
	var receipt agentbotv1.PlatformAssistantReceipt
	if json.Unmarshal(out, &receipt) != nil || receipt.Status != "completed" || receipt.Target == nil || receipt.Target.Kind != "thread" || receipt.ParentDelegationID != "" {
		t.Fatalf("normalized receipt=%s", out)
	}
	seenKind = receipt.Target.Kind
	if seenKind != "thread" {
		t.Fatalf("kind=%q", seenKind)
	}
	out, err = session.CallTool(ctx, workspaceagent.PlatformAssistantDelegateToolName, json.RawMessage(`{"question":"检查未落库派发","delegationId":"","target":{"kind":"","id":""}}`))
	if err != nil {
		t.Fatalf("empty responses target failed: %v", err)
	}
	receipt = agentbotv1.PlatformAssistantReceipt{}
	if json.Unmarshal(out, &receipt) != nil || receipt.Status != "completed" || receipt.Target != nil {
		t.Fatalf("empty target receipt=%s", out)
	}
	if _, err := f.tool(t).Execute(ctx, agentruntime.RuntimeToolCall{TurnID: turn.ID, WorkspaceID: turn.WorkspaceID, Name: workspaceagent.PlatformAssistantDelegateToolName, Arguments: json.RawMessage(`{"question":"检查","target":{"kind":"project_work_item","id":"w"}}`)}); !errors.Is(err, agentruntime.ErrRuntimeToolInvalidArguments) {
		t.Fatalf("unsupported target kind err=%v", err)
	}
}
