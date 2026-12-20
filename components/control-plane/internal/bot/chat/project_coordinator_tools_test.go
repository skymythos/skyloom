package workspaceagent_test

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

func TestNativeCodeDeliveryRulesCoverPrivateGroupAndCoordinator(t *testing.T) {
	group := workspaceagent.Turn{Instructions: &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{{Kind: "group_context"}}}}
	for _, prompt := range []string{workspaceagent.NativeBaseInstructions(), workspaceagent.NativeTurnBaseInstructions(group), workspaceagent.ProjectCoordinatorPrompt("")} {
		for _, rule := range []string{"独立 git worktree", "PR/MR", "用户原始 prompt", "allow_commit_and_push", "项目资料的 Instructions", "fetch 失败", "不静默回退", "project_thread_publish__v1"} {
			if !strings.Contains(prompt, rule) {
				t.Errorf("native role lost delivery rule %q", rule)
			}
		}
	}
}

func TestCoordinatorToolsKeepDispatchAndEvidenceWithoutSynchronousExecution(t *testing.T) {
	definitions := []agentruntime.RuntimeToolDefinition{
		{Kind: agentruntime.RuntimeToolQuery, Name: "project_thread_list", Version: "v1"},
		{Kind: agentruntime.RuntimeToolQuery, Name: "workflow_get", Version: "v1"},
		{Kind: agentruntime.RuntimeToolCommand, Name: "project_thread_dispatch", Version: "v1"},
		{Kind: agentruntime.RuntimeToolCommand, Name: "project_thread_dispatch_stop", Version: "v1"},
		{Kind: agentruntime.RuntimeToolCommand, Name: "project_thread_review", Version: "v1"},
		{Kind: agentruntime.RuntimeToolCommand, Name: "project_memory_remember", Version: "v1"},
		{Kind: agentruntime.RuntimeToolQuery, Name: "skymythos_role_members", Version: "v1"},
		{Kind: agentruntime.RuntimeToolCommand, Name: "skymythos_role_ensure_member", Version: "v1"},
		{Kind: agentruntime.RuntimeToolCommand, Name: "skymythos_role_delegate", Version: "v1"},
		{Kind: agentruntime.RuntimeToolProposal, Name: "agent_hub_recommend", Version: "v1"},
		{Kind: agentruntime.RuntimeToolCommand, Name: "role_agent_delegate", Version: "v1"},
		{Kind: agentruntime.RuntimeToolCommand, Name: "role_agent_status", Version: "v1"},
		{Kind: agentruntime.RuntimeToolCommand, Name: "workflow_execute", Version: "v1"},
		{Kind: agentruntime.RuntimeToolCommand, Name: "file_write", Version: "v1"},
		{Kind: agentruntime.RuntimeToolCommand, Name: "project_thread_execute_future", Version: "v1"},
		{Kind: agentruntime.RuntimeToolProposal, Name: "prepare_workflow", Version: "v1"},
		{Kind: agentruntime.RuntimeToolCommand, Name: "start_workflow", Version: "v1"},
		{Kind: agentruntime.RuntimeToolProposal, Name: "prepare_execution_future", Version: "v1"},
		{Kind: agentruntime.RuntimeToolProposal, Name: "platform_resource_create", Version: "v1"},
	}
	for index := range definitions {
		definitions[index].Description = "fixture"
		definitions[index].InputSchema, definitions[index].OutputSchema = json.RawMessage(`{"type":"object"}`), json.RawMessage(`{"type":"object"}`)
		definitions[index].Timeout, definitions[index].MaxOutputBytes = time.Second, 1024
	}
	tools, err := agentruntime.NewRuntimeTools(definitions, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	filtered := workspaceagent.CoordinatorRuntimeTools(tools, true)
	var names []string
	for _, tool := range filtered {
		names = append(names, tool.Definition().ProviderName())
	}
	want := []string{
		"project_thread_list__v1", "workflow_get__v1", "project_thread_dispatch__v1",
		"project_thread_dispatch_stop__v1", "project_thread_review__v1", "project_memory_remember__v1",
		"skymythos_role_members__v1", "skymythos_role_ensure_member__v1", "skymythos_role_delegate__v1",
		"agent_hub_recommend__v1", "role_agent_delegate__v1", "role_agent_status__v1",
	}
	if !slices.Equal(names, want) {
		t.Fatalf("coordinator tool exposure=%v", names)
	}
	if len(workspaceagent.CoordinatorRuntimeTools(tools, false)) != len(tools) {
		t.Fatal("ordinary execution tools were changed")
	}
}

func TestNativeWorkspaceInstructionsRequireArtifactsForDeliverables(t *testing.T) {
	instructions := workspaceagent.NativeWorkspaceInstructionsForTest(false)
	for _, want := range []string{"inputs/", "repositories/", "artifacts/", "禁止在会话根目录", "artifacts/outputs/"} {
		if !strings.Contains(instructions, want) {
			t.Errorf("nativeWorkspaceInstructions(false) missing %q: %s", want, instructions)
		}
	}
}

func TestProjectCoordinatorPromptDeduplicatesRouteSections(t *testing.T) {
	prompt := workspaceagent.ProjectCoordinatorPrompt(workspaceagent.ProjectThreadPrompt)
	for _, route := range []string{"Route A", "Route B", "Route C", "Route D"} {
		if got := strings.Count(prompt, route); got != 1 {
			t.Fatalf("expected %s once in coordinator prompt, got %d", route, got)
		}
	}
}
