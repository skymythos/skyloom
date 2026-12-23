package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

// 平台助手真正执行新增诊断工具，子助手轮次须映射回活动父轮次，父委托的 Task 范围不能丢失。
func TestDelegatedSandboxToolExecutesWithParentTurnAndPinnedTaskScope(t *testing.T) {
	f := newAssistantDelegationFixture(t)
	(*f.app.TurnsForTest().RepositoryPtrForTest()) = &localEventRepository{Repository: f.repository}
	parent := f.tracker.CurrentLeaseForTest().Turn
	calls := 0
	f.app.SandboxDiagnostics = sandboxDiagnosticFunc(func(ctx context.Context, p iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
		calls++
		current, found := iam.PrincipalFromContext(ctx)
		if !found || current.SubjectID != p.SubjectID || p.SubjectID != parent.UserID {
			t.Fatal("delegated tool lost authoritative caller")
		}
		want := sandboxdiagnostic.Target{Kind: "task", ID: "task-a", WorkspaceID: parent.WorkspaceID, OwnerID: parent.UserID, WorkNodeID: "node-a", Attempt: 4, ExecutionGeneration: 1}
		if request.Target != want {
			t.Fatalf("diagnostic target=%+v want=%+v", request.Target, want)
		}
		detail, err := f.app.TurnsForTest().RepositoryForTest().GetConversation(ctx, p.SubjectID, parent.WorkspaceID, parent.ConversationID)
		if err != nil {
			t.Fatal(err)
		}
		found = false
		for _, event := range detail.Events {
			var saved workspaceagent.SandboxDiagnosticReceipt
			if string(event.Type) == workspaceagent.SandboxDiagnosticEvent && json.Unmarshal(event.Data, &saved) == nil && saved.DelegationID == request.DelegationID {
				if event.TurnID != parent.ID || saved.Status != "running" {
					t.Fatalf("diagnostic receipt escaped parent turn: %+v", event)
				}
				found = true
			}
		}
		if !found {
			t.Fatal("diagnostic executed before parent-turn receipt was persisted")
		}
		return sandboxdiagnostic.Report{DelegationID: request.DelegationID, ContextID: request.ContextID, Target: request.Target, Status: "completed", Text: "Sandbox evidence available"}, nil
	})
	f.app.SidecarForTest().Runtime = assistantDelegationRuntimeFunc(func(ctx context.Context, request agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		if request.TurnID == parent.ID {
			t.Fatal("assistant reused parent runtime identity")
		}
		tool := localTool(request.AdditionalTools, workspaceagent.SandboxDiagnosticToolName)
		if tool.Definition().ProviderName() != workspaceagent.SandboxDiagnosticToolName {
			t.Fatal("platform assistant did not receive sandbox diagnostic tool")
		}
		output, err := tool.Execute(ctx, agentruntime.RuntimeToolCall{Name: workspaceagent.SandboxDiagnosticToolName, TurnID: request.TurnID, WorkspaceID: request.WorkspaceID,
			Arguments: json.RawMessage(`{"question":"查看失败现场","target":{"kind":"task","id":"task-a"}}`)})
		if err != nil {
			t.Fatal(err)
		}
		var receipt workspaceagent.SandboxDiagnosticReceipt
		if json.Unmarshal(output, &receipt) != nil || receipt.Status != "completed" || receipt.Target.Attempt != 4 {
			t.Fatalf("diagnostic output=%s", output)
		}
		return agentruntime.RuntimeResult{Text: "已核对 Sandbox 证据。"}, nil
	})
	receipt := f.call(t, `{"question":"检查Task","target":{"kind":"task","id":"task-a","workNodeId":"node-a","attempt":4,"generation":1}}`)
	if receipt.Status != "completed" || calls != 1 {
		t.Fatalf("assistant receipt=%+v diagnostic calls=%d", receipt, calls)
	}
}

func TestDelegatedSandboxToolRejectsTurnWorkspaceCancellationAndRevocation(t *testing.T) {
	for _, scenario := range []string{"wrong turn", "wrong workspace", "canceled parent", "revoked caller"} {
		t.Run(scenario, func(t *testing.T) {
			f := newAssistantDelegationFixture(t)
			(*f.app.TurnsForTest().RepositoryPtrForTest()) = &localEventRepository{Repository: f.repository}
			calls := 0
			f.app.SandboxDiagnostics = sandboxDiagnosticFunc(func(context.Context, iam.Principal, sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
				calls++
				return sandboxdiagnostic.Report{}, nil
			})
			parent, cancel := context.WithCancel(t.Context())
			defer cancel()
			request := f.request()
			detail, err := f.repository.GetConversation(t.Context(), f.principal.SubjectID, request.WorkspaceID, request.ConversationID)
			if err != nil {
				t.Fatal(err)
			}
			tools, err := f.app.DelegatedSandboxToolsForTest(parent, f.principal, request, request.Receipt, detail)
			if err != nil || len(tools) != 1 {
				t.Fatalf("tools=%d err=%v", len(tools), err)
			}
			call := agentruntime.RuntimeToolCall{Name: workspaceagent.SandboxDiagnosticToolName, TurnID: request.Receipt.DelegationID, WorkspaceID: request.WorkspaceID,
				Arguments: json.RawMessage(`{"question":"检查","target":{"kind":"task","id":"task-a"}}`)}
			switch scenario {
			case "wrong turn":
				call.TurnID = request.TurnID
			case "wrong workspace":
				call.WorkspaceID = "other"
			case "canceled parent":
				cancel()
			case "revoked caller":
				f.principals.principal = iam.Principal{SubjectID: f.principal.SubjectID}
			}
			if _, err := tools[0].Execute(t.Context(), call); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
				t.Fatalf("boundary error=%v", err)
			}
			if calls != 0 {
				t.Fatal("unauthorized delegated diagnostic executed")
			}
		})
	}
}

func TestDelegatedSandboxToolsRequireExistingParentTurn(t *testing.T) {
	f := newAssistantDelegationFixture(t)
	(*f.app.TurnsForTest().RepositoryPtrForTest()) = &localEventRepository{Repository: f.repository}
	f.app.SandboxDiagnostics = sandboxDiagnosticFunc(func(context.Context, iam.Principal, sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
		return sandboxdiagnostic.Report{}, nil
	})
	request := f.request()
	if _, err := f.app.DelegatedSandboxToolsForTest(t.Context(), f.principal, request, request.Receipt, workspaceagent.ConversationDetail{Turns: []workspaceagent.Turn{{ID: "another"}}}); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("missing parent turn=%v", err)
	}
	target, err := workspaceagent.BindSandboxDiagnosticTarget(sandboxdiagnostic.Target{Kind: "development", ID: "conversation-a", Generation: 3},
		agentbotv1.PlatformAssistantTarget{Kind: "conversation", ID: "conversation-a"})
	if err != nil || target != (sandboxdiagnostic.Target{Kind: "development", ID: "conversation-a", Generation: 3}) {
		t.Fatalf("conversation scope=%+v err=%v", target, err)
	}
}
