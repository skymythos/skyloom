package application

import (
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"strings"
	"testing"
)

func TestAutomationDraftUsesCurrentIdentityAndNoTools(t *testing.T) {
	t.Parallel()
	runtime := &platformAssistantRuntimeFixture{result: agentruntime.RuntimeResult{Text: "最终方案：增加取消和重试测试；验收全部通过。"}}
	assistant, principal, operations := newAssistantFixture(t, runtime)
	text, err := assistant.DraftAutomationPlan(t.Context(), "user-1", "workspace-a", "message-plan", "甲建议加超时；乙说本次先做取消和重试，大家同意。")
	if err != nil || !strings.Contains(text, "取消") {
		t.Fatal(text, err)
	}
	if len(runtime.request.AdditionalTools) != 0 || len(runtime.request.ToolDefinitions) != 0 || runtime.request.Budget.MaxModelCalls != 1 || operations.invoked != 0 {
		t.Fatal("planning exposed execution tools")
	}
	principal.principal.WorkspaceIDs = nil
	if _, err = assistant.DraftAutomationPlan(t.Context(), "user-1", "workspace-a", "message-plan", "text"); err == nil {
		t.Fatal("revoked actor invoked planner")
	}
}
