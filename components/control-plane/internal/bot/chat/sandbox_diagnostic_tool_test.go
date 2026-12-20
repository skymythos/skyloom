package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

type sandboxDiagnosticFunc func(context.Context, iam.Principal, sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error)

func (f sandboxDiagnosticFunc) DiagnoseSandbox(ctx context.Context, p iam.Principal, r sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
	return f(ctx, p, r)
}

func diagnosticFixtureTool(t *testing.T, f *assistantDelegationFixture) agentruntime.RuntimeTool {
	t.Helper()
	tools, err := f.worker.SandboxDiagnosticToolsForTest(f.tracker.CurrentLeaseForTest().Turn, func(ctx context.Context, event workspaceagent.Event) error {
		return f.tracker.AppendEventForTest(ctx, event.Type, event.Data)
	})
	if err != nil || len(tools) != 1 {
		t.Fatalf("tools=%v err=%v", tools, err)
	}
	return tools[0]
}
func diagnosticFixtureCall(t *testing.T, f *assistantDelegationFixture, raw string) (workspaceagent.SandboxDiagnosticReceipt, error) {
	t.Helper()
	turn := f.tracker.CurrentLeaseForTest().Turn
	output, err := diagnosticFixtureTool(t, f).Execute(iam.WithPrincipal(t.Context(), f.principal), agentruntime.RuntimeToolCall{Name: workspaceagent.SandboxDiagnosticToolName, WorkspaceID: turn.WorkspaceID, TurnID: turn.ID, Arguments: json.RawMessage(raw)})
	var receipt workspaceagent.SandboxDiagnosticReceipt
	if err == nil {
		err = json.Unmarshal(output, &receipt)
	}
	return receipt, err
}

func TestSandboxDiagnosticPersistsBeforeExecutionAndFollowsReport(t *testing.T) {
	f := newAssistantDelegationFixture(t)
	var requests []sandboxdiagnostic.Request
	f.worker.ConfigPtrForTest().SandboxDiagnostics = sandboxDiagnosticFunc(func(ctx context.Context, p iam.Principal, r sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
		requests = append(requests, r)
		detail, _ := f.repository.GetConversation(ctx, p.SubjectID, r.Target.WorkspaceID, f.tracker.CurrentLeaseForTest().Turn.ConversationID)
		saved, found := workspaceagent.FindSandboxDiagnostic(detail, r.DelegationID)
		if !found || saved.Status != "running" || r.UserID != "user-a" || r.Target.OwnerID != "user-a" {
			t.Fatal("execution preceded durable receipt or lost identity")
		}
		r.Target.Generation = 3
		return sandboxdiagnostic.Report{DelegationID: r.DelegationID, ContextID: r.ContextID, Status: "completed", Target: r.Target, Text: "Git checkout 未完成；没有重试业务。", Evidence: []sandboxdiagnostic.Evidence{{Source: "git", Text: "no checkout"}}}, nil
	})
	first, err := diagnosticFixtureCall(t, f, `{"question":"检查克隆","target":{"kind":"project","id":"project-a"}}`)
	if err != nil || first.Status != "completed" {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	raw, _ := json.Marshal(map[string]any{"question": "是否有目录证据？", "delegationId": first.DelegationID})
	second, err := diagnosticFixtureCall(t, f, string(raw))
	if err != nil || second.ContextID != first.ContextID || len(requests) != 2 {
		t.Fatalf("followup=%+v err=%v", second, err)
	}
	if requests[1].Target != first.Target || !reflect.DeepEqual(requests[1].History, []sandboxdiagnostic.Message{{Role: "user", Text: "检查克隆"}, {Role: "assistant", Text: first.Text}}) {
		t.Fatalf("history=%+v", requests[1])
	}
}

func TestSandboxDiagnosticRejectsRevokedIdentityAndForeignHistory(t *testing.T) {
	f := newAssistantDelegationFixture(t)
	calls := 0
	f.worker.ConfigPtrForTest().SandboxDiagnostics = sandboxDiagnosticFunc(func(context.Context, iam.Principal, sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
		calls++
		return sandboxdiagnostic.Report{}, nil
	})
	if _, err := diagnosticFixtureCall(t, f, `{"question":"继续","delegationId":"another-conversation-receipt"}`); err == nil {
		t.Fatalf("foreign history: %v", err)
	}
	f.principals.principal = iam.Principal{SubjectID: "user-a"}
	if _, err := diagnosticFixtureCall(t, f, `{"question":"检查","target":{"kind":"task","id":"task-a"}}`); err == nil {
		t.Fatalf("revoked identity: %v", err)
	}
	if calls != 0 {
		t.Fatal("unauthorized diagnostic executed")
	}
}

func TestSandboxDiagnosticFailureIsRecordedWithoutLeakingError(t *testing.T) {
	f := newAssistantDelegationFixture(t)
	f.worker.ConfigPtrForTest().SandboxDiagnostics = sandboxDiagnosticFunc(func(context.Context, iam.Principal, sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
		return sandboxdiagnostic.Report{}, errors.New("secret-upstream-key")
	})
	receipt, err := diagnosticFixtureCall(t, f, `{"question":"检查","target":{"kind":"task","id":"task-a"}}`)
	if err != nil || receipt.Status != "failed" {
		t.Fatalf("receipt=%+v err=%v", receipt, err)
	}
	detail, _ := f.repository.GetConversation(t.Context(), "user-a", "workspace-a", f.tracker.CurrentLeaseForTest().Turn.ConversationID)
	saved, found := workspaceagent.FindSandboxDiagnostic(detail, receipt.DelegationID)
	if !found || saved.Status != "failed" || saved.Text != receipt.Text {
		t.Fatal("failure not saved")
	}
}

func TestScopedSandboxDiagnosticCannotEscapeParentResource(t *testing.T) {
	f := newAssistantDelegationFixture(t)
	calls := 0
	scope := workspaceagent.ScopedSandboxDiagnosticDelegatorForTest(workspaceagent.TestScopedSandboxDiagnosticDelegator{Target: f.request().Receipt.Target, Delegate: sandboxDiagnosticFunc(func(_ context.Context, _ iam.Principal, r sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
		calls++
		if r.Target.WorkNodeID != "node-a" || r.Target.Attempt != 4 || r.Target.ExecutionGeneration != 1 {
			t.Fatalf("lost scope: %+v", r.Target)
		}
		return sandboxdiagnostic.Report{}, nil
	})})
	for _, target := range []sandboxdiagnostic.Target{{Kind: "task", ID: "other"}, {Kind: "task", ID: "task-a", WorkNodeID: "other"}, {Kind: "task", ID: "task-a", Attempt: 5}, {Kind: "task", ID: "task-a", ExecutionGeneration: 2}} {
		if _, err := scope.DiagnoseSandbox(t.Context(), f.principal, sandboxdiagnostic.Request{Target: target}); !errors.Is(err, workspaceagent.ErrForbidden) {
			t.Fatalf("scope accepted: %+v %v", target, err)
		}
	}
	_, err := scope.DiagnoseSandbox(t.Context(), f.principal, sandboxdiagnostic.Request{Target: sandboxdiagnostic.Target{Kind: "task", ID: "task-a"}})
	if err != nil || calls != 1 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}
