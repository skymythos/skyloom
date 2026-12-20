package workspaceagent_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
)

func assertWorkflowCredentialPrompt(t *testing.T, prompt string) {
	t.Helper()
	for _, guidance := range []string{"requires_configuration", "configurationLink", "不得回退到平台凭据"} {
		if !strings.Contains(prompt, guidance) {
			t.Fatalf("missing credential guidance %q", guidance)
		}
	}
}

func TestWorkflowReportsMissingCredentialsAndResumesSameProposal(t *testing.T) {
	tools, _, turn, principal := newWorkflowTestTools(t, workspaceagent.ActionModeAutomatic, false)
	required := taskcontract.NewTaskCredentialsRequired(turn.WorkspaceID, []taskcontract.CredentialRequirement{
		{Kind: "llm", GatewayID: "platform", Model: "deepseek-v4-flash", Message: "请配置个人模型 API Key。"},
		{Kind: "git", Message: "请完成个人 Git 连接授权。"},
	})
	creator := &taskCreatorRecorder{err: fmt.Errorf("preflight: %w", required)}
	executor, err := workspaceagent.NewTaskActionExecutor(workspaceagent.TaskActionExecutorConfig{Tasks: creator})
	if err != nil {
		t.Fatal(err)
	}
	if err = tools.ConfigPtrForTest().Proposals.SetActionExecutor(executor); err != nil {
		t.Fatal(err)
	}
	resolved, prompt, err := tools.ResolveTurnTools(t.Context(), principal, turn)
	if err != nil {
		t.Fatal(err)
	}
	assertWorkflowCredentialPrompt(t, prompt)
	blocked := callWorkflowTool(t, resolved, workspaceagent.PrepareWorkflowToolName, turn, workflowPrepareArguments())
	if blocked["status"] != "requires_configuration" || blocked["code"] != "task.credentials_required" || blocked["taskId"] != nil || blocked["configurationLink"] != "/w/workspace-a/connectors" {
		t.Fatalf("credential guidance = %#v", blocked)
	}
	missing, ok := blocked["missing"].([]any)
	if !ok || len(missing) != 2 {
		t.Fatalf("missing credentials = %#v", blocked)
	}
	proposalID := blocked["proposalId"].(string)
	again := callWorkflowTool(t, resolved, workspaceagent.StartWorkflowToolName, turn, map[string]any{"proposalId": proposalID})
	if again["status"] != "requires_configuration" || again["proposalId"] != proposalID {
		t.Fatalf("unconfigured retry = %#v", again)
	}
	creator.err = nil
	applied := callWorkflowTool(t, resolved, workspaceagent.StartWorkflowToolName, turn, map[string]any{"proposalId": proposalID})
	if applied["status"] != "applied" || applied["taskId"] != "task-1" || applied["proposalId"] != proposalID {
		t.Fatalf("configured retry = %#v", applied)
	}
	calls := creator.calls
	callWorkflowTool(t, resolved, workspaceagent.StartWorkflowToolName, turn, map[string]any{"proposalId": proposalID})
	if creator.calls != calls {
		t.Fatal("applied proposal executed twice")
	}
}

func TestWorkflowCredentialFailurePreservesOtherErrors(t *testing.T) {
	cause := errors.New("credential repository unavailable")
	if output, err := workspaceagent.WorkflowCreationFailure(workspaceagent.Turn{}, workspaceagent.ActionProposal{}, cause); output != nil || !errors.Is(err, cause) {
		t.Fatalf("service failure output=%s error=%v", output, err)
	}
	required := taskcontract.NewTaskCredentialsRequired("workspace-a", []taskcontract.CredentialRequirement{{Kind: "git", Message: "请完成 Git 授权。"}})
	if _, err := workspaceagent.WorkflowCreationFailure(workspaceagent.Turn{}, workspaceagent.ActionProposal{}, required); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("invalid proposal error = %v", err)
	}
}
