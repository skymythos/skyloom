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
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// A governed DesignSession must not displace the independent frozen Skill reader.
// The fallback worker path is used when AgentSessions is not configured.
func TestFallbackDesignSessionRetainsFrozenSystemSkillReader(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: "workspace-a", UserID: "user-a", Text: "review", IdempotencyKey: "design-system-skill",
		PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256,
		DesignSession: &workspaceagent.DesignSession{ID: "session-a", AssetKind: workspaceagent.DesignAssetFlow, AssetName: "delivery", BaseRevision: 1},
		Instructions:  &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{{Kind: "system_skill", ID: "skill-a", Name: "Review", Version: "1.0.0", Enabled: true, Content: "Review changes", Files: []api.InstructionFile{{Path: "SKILL.md", Content: []byte("Frozen review rules")}}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	designTools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{{Kind: agentruntime.RuntimeToolCommand, Name: "design_apply", Version: "v1", Description: "Apply design", InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024}}, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	runtime := &workerRuntime{}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{Repository: repository, Runtime: runtime, Principals: workerPrincipalResolver{principal: iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}}, PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}}, Models: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://gateway.invalid/v1", Model: "test"}}, DesignTools: workerDesignResolver{tools: designTools}, WorkerID: "review-worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := worker.ProcessOne(t.Context()); err != nil || !processed {
		t.Fatalf("ProcessOne = %v, %v", processed, err)
	}
	if runtime.request.TurnID != accepted.Turn.ID || !strings.Contains(runtime.request.SystemPrompt, "system_skill_read__v1") {
		t.Fatalf("frozen instruction absent from request: %+v", runtime.request)
	}
	tools, err := agentruntime.ResolveRuntimeTools(runtime.request)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, tool := range tools {
		if tool.Definition().ProviderName() == "system_skill_read__v1" {
			found = true
			result, err := tool.Execute(t.Context(), agentruntime.RuntimeToolCall{TurnID: accepted.Turn.ID, WorkspaceID: "workspace-a", Name: "system_skill_read__v1", Arguments: json.RawMessage(`{"skillId":"skill-a","path":"SKILL.md"}`)})
			if err != nil || !strings.Contains(string(result), "Frozen review rules") {
				t.Fatalf("frozen reader = %s, %v", result, err)
			}
		}
	}
	if !found {
		t.Fatal("system prompt advertised system_skill_read__v1 but DesignSession removed the tool")
	}
}

func TestLocalNativeBridgeReadsOnlyAcceptedFrozenSystemSkill(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: "workspace-a", UserID: "user-a", Text: "review", IdempotencyKey: "native-system-skill",
		PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256,
		Instructions: &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{{Kind: "system_skill", ID: "skill-a", Name: "Review", Version: "1.0.0", Enabled: true, Files: []api.InstructionFile{{Path: "SKILL.md", Content: []byte("Frozen native rules")}}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "review-native", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}}); err != nil {
		t.Fatal(err)
	}
	var localTurn api.Turn
	if err = workspaceagent.ConvertLocal(accepted.Turn, &localTurn); err != nil {
		t.Fatal(err)
	}
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	bridge := &localCapabilityBridge{}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{Config: workspaceagent.WorkerConfig{Repository: &localEventRepository{Repository: repository}, Principals: &capabilityPrincipalResolver{principal: principal}, SessionCapabilities: bridge}})
	run := native.RunRequest{WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID}
	_, _, closeBridge, err := worker.LocalCapabilities(t.Context(), principal, run, api.Accept{Turn: localTurn})
	if err != nil {
		t.Fatal(err)
	}
	defer closeBridge()
	localTurn.Instructions.Sources[0].Files[0].Content[0] = 'X'
	reader := localTool(bridge.tools, "system_skill_read__v1")
	if reader.Definition().ProviderName() != "system_skill_read__v1" {
		t.Fatalf("reader missing from native platform bridge: %+v", bridge.tools)
	}
	result, err := reader.Execute(t.Context(), agentruntime.RuntimeToolCall{WorkspaceID: run.WorkspaceID, TurnID: run.TurnID, Name: "system_skill_read__v1", Arguments: json.RawMessage(`{"skillId":"skill-a","path":"SKILL.md"}`)})
	if err != nil || !strings.Contains(string(result), "Frozen native rules") {
		t.Fatalf("native frozen reader = %s, %v", result, err)
	}
	if _, err = reader.Execute(t.Context(), agentruntime.RuntimeToolCall{WorkspaceID: "workspace-b", TurnID: run.TurnID, Name: "system_skill_read__v1", Arguments: json.RawMessage(`{"skillId":"skill-a","path":"SKILL.md"}`)}); err == nil {
		t.Fatal("native frozen reader accepted a foreign Workspace")
	}
}

// 不能向模型宣称可读取 Skill，却未注册实际 MCP 能力。
func TestLocalSystemSkillRequiresCapabilityBridge(t *testing.T) {
	worker := &workspaceagent.Worker{}
	accepted := api.Accept{Turn: api.Turn{Instructions: &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{{Kind: "system_skill", Enabled: true}}}}}
	_, _, _, err := worker.LocalCapabilities(t.Context(), iam.Principal{}, native.RunRequest{}, accepted)
	if !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("missing bridge error = %v", err)
	}
}
