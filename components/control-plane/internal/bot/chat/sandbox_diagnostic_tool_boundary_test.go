package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

func TestSandboxDiagnosticRejectsInvalidScopeBeforeExecution(t *testing.T) {
	for _, scenario := range []string{"missing identity", "different subject", "different turn", "different workspace", "workspace denied", "revoked caller", "canceled context", "expired turn"} {
		t.Run(scenario, func(t *testing.T) {
			f := newAssistantDelegationFixture(t)
			calls := 0
			f.worker.ConfigPtrForTest().SandboxDiagnostics = sandboxDiagnosticFunc(func(_ context.Context, _ iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
				calls++
				return sandboxdiagnostic.Report{DelegationID: request.DelegationID, ContextID: request.ContextID, Target: request.Target, Status: "completed", Text: "must not publish"}, nil
			})
			turn := f.tracker.CurrentLeaseForTest().Turn
			tool := diagnosticFixtureTool(t, f)
			call := agentruntime.RuntimeToolCall{Name: workspaceagent.SandboxDiagnosticToolName, TurnID: turn.ID, WorkspaceID: turn.WorkspaceID,
				Arguments: json.RawMessage(`{"question":"检查","target":{"kind":"project","id":"project-a"}}`)}
			ctx := iam.WithPrincipal(t.Context(), f.principal)
			wantErr := agentruntime.ErrRuntimeToolInvocation
			switch scenario {
			case "missing identity":
				ctx = t.Context()
			case "different subject":
				ctx = iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "user-b", WorkspaceIDs: []string{turn.WorkspaceID}})
			case "different turn":
				call.TurnID = "another-turn"
			case "different workspace":
				call.WorkspaceID = "workspace-b"
			case "workspace denied":
				ctx = iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: f.principal.SubjectID})
			case "revoked caller":
				f.principals.principal = iam.Principal{SubjectID: f.principal.SubjectID}
			case "canceled context":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
				wantErr = context.Canceled
			case "expired turn":
				if _, _, err := f.service.CancelTurn(t.Context(), turn.UserID, turn.WorkspaceID, turn.ConversationID, turn.ID, turn.Revision); err != nil {
					t.Fatal(err)
				}
			}
			output, err := tool.Execute(ctx, call)
			if !errors.Is(err, wantErr) || len(output) != 0 || calls != 0 {
				t.Fatalf("output=%s calls=%d err=%v", output, calls, err)
			}
			detail, err := f.repository.GetConversation(t.Context(), turn.UserID, turn.WorkspaceID, turn.ConversationID)
			if err != nil {
				t.Fatal(err)
			}
			for _, event := range detail.Events {
				if string(event.Type) == workspaceagent.SandboxDiagnosticEvent {
					t.Fatalf("rejected invocation published receipt: %s", event.Data)
				}
			}
		})
	}
}

func TestSandboxDiagnosticCancellationDuringPersistenceOrExecution(t *testing.T) {
	for _, scenario := range []string{"running receipt persistence", "delegator execution"} {
		t.Run(scenario, func(t *testing.T) {
			f := newAssistantDelegationFixture(t)
			ctx, cancel := context.WithCancel(iam.WithPrincipal(t.Context(), f.principal))
			defer cancel()
			calls := 0
			f.worker.ConfigPtrForTest().SandboxDiagnostics = sandboxDiagnosticFunc(func(callCtx context.Context, _ iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
				calls++
				if scenario == "delegator execution" {
					cancel()
					if !errors.Is(callCtx.Err(), context.Canceled) {
						t.Fatal("delegator did not receive the caller cancellation")
					}
				}
				return sandboxdiagnostic.Report{DelegationID: request.DelegationID, ContextID: request.ContextID, Target: request.Target, Status: "completed", Text: "must not publish"}, nil
			})
			turn := f.tracker.CurrentLeaseForTest().Turn
			recorded := 0
			tools, err := f.worker.SandboxDiagnosticToolsForTest(turn, func(recordCtx context.Context, event workspaceagent.Event) error {
				if err := f.tracker.AppendEventForTest(recordCtx, event.Type, event.Data); err != nil {
					return err
				}
				recorded++
				if scenario == "running receipt persistence" {
					cancel()
				}
				return nil
			})
			if err != nil || len(tools) != 1 {
				t.Fatalf("tools=%d err=%v", len(tools), err)
			}
			_, err = tools[0].Execute(ctx, agentruntime.RuntimeToolCall{Name: workspaceagent.SandboxDiagnosticToolName, TurnID: turn.ID, WorkspaceID: turn.WorkspaceID,
				Arguments: json.RawMessage(`{"question":"检查","target":{"kind":"project","id":"project-a"}}`)})
			wantCalls := 0
			if scenario == "delegator execution" {
				wantCalls = 1
			}
			if !errors.Is(err, context.Canceled) || calls != wantCalls || recorded != 1 {
				t.Fatalf("calls=%d recorded=%d err=%v", calls, recorded, err)
			}
			detail, err := f.repository.GetConversation(t.Context(), turn.UserID, turn.WorkspaceID, turn.ConversationID)
			if err != nil {
				t.Fatal(err)
			}
			receipts := 0
			for _, event := range detail.Events {
				if string(event.Type) != workspaceagent.SandboxDiagnosticEvent {
					continue
				}
				var receipt workspaceagent.SandboxDiagnosticReceipt
				if err := json.Unmarshal(event.Data, &receipt); err != nil {
					t.Fatal(err)
				}
				if receipt.Status != "running" {
					t.Fatalf("canceled diagnosis published terminal receipt: %+v", receipt)
				}
				receipts++
			}
			if receipts != 1 {
				t.Fatalf("persisted running receipts=%d", receipts)
			}
		})
	}
}

func TestSandboxDiagnosticDoesNotExecuteWithoutDurableReceipt(t *testing.T) {
	f := newAssistantDelegationFixture(t)
	calls := 0
	f.worker.ConfigPtrForTest().SandboxDiagnostics = sandboxDiagnosticFunc(func(context.Context, iam.Principal, sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
		calls++
		return sandboxdiagnostic.Report{}, nil
	})
	storageErr := errors.New("receipt storage unavailable")
	turn := f.tracker.CurrentLeaseForTest().Turn
	stored := false
	tools, err := f.worker.SandboxDiagnosticToolsForTest(turn, func(context.Context, workspaceagent.Event) error { stored = true; return storageErr })
	if err != nil || len(tools) != 1 {
		t.Fatalf("tools=%d err=%v", len(tools), err)
	}
	_, err = tools[0].Execute(iam.WithPrincipal(t.Context(), f.principal), agentruntime.RuntimeToolCall{Name: workspaceagent.SandboxDiagnosticToolName, TurnID: turn.ID, WorkspaceID: turn.WorkspaceID,
		Arguments: json.RawMessage(`{"question":"检查","target":{"kind":"project","id":"project-a"}}`)})
	if !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) || calls != 0 || !stored {
		t.Fatalf("diagnostic calls=%d err=%v", calls, err)
	}
}

func TestSandboxDiagnosticRejectsRevocationAndMismatchedReportAfterExecution(t *testing.T) {
	for _, scenario := range []string{"revoked caller", "different context", "different target"} {
		t.Run(scenario, func(t *testing.T) {
			f := newAssistantDelegationFixture(t)
			calls := 0
			f.worker.ConfigPtrForTest().SandboxDiagnostics = sandboxDiagnosticFunc(func(_ context.Context, _ iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
				calls++
				report := sandboxdiagnostic.Report{DelegationID: request.DelegationID, ContextID: request.ContextID, Status: "completed", Target: request.Target, Text: "not publishable"}
				switch scenario {
				case "revoked caller":
					f.principals.principal = iam.Principal{SubjectID: f.principal.SubjectID}
				case "different context":
					report.ContextID = "another-context"
				case "different target":
					report.Target.ID = "another-project"
				}
				return report, nil
			})
			_, err := diagnosticFixtureCall(t, f, `{"question":"检查","target":{"kind":"project","id":"project-a"}}`)
			if !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) || calls != 1 {
				t.Fatalf("report boundary error=%v diagnostic calls=%d", err, calls)
			}
			detail, err := f.repository.GetConversation(t.Context(), f.principal.SubjectID, "workspace-a", f.tracker.CurrentLeaseForTest().Turn.ConversationID)
			if err != nil {
				t.Fatal(err)
			}
			for _, event := range detail.Events {
				var saved workspaceagent.SandboxDiagnosticReceipt
				if string(event.Type) == workspaceagent.SandboxDiagnosticEvent && json.Unmarshal(event.Data, &saved) == nil && saved.Status != "running" {
					t.Fatal("untrusted result was persisted")
				}
			}
		})
	}
}

func TestSandboxDiagnosticFollowupCannotSwitchTarget(t *testing.T) {
	f := newAssistantDelegationFixture(t)
	calls := 0
	f.worker.ConfigPtrForTest().SandboxDiagnostics = sandboxDiagnosticFunc(func(_ context.Context, _ iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
		calls++
		return sandboxdiagnostic.Report{DelegationID: request.DelegationID, ContextID: request.ContextID, Target: request.Target, Status: "completed", Text: "saved evidence"}, nil
	})
	first, err := diagnosticFixtureCall(t, f, `{"question":"检查","target":{"kind":"project","id":"project-a"}}`)
	if err != nil {
		t.Fatal(err)
	}
	input, _ := json.Marshal(workspaceagent.SandboxDiagnosticInput{Question: "继续", DelegationID: first.DelegationID, Target: sandboxdiagnostic.Target{Kind: "project", ID: "another-project"}})
	if _, err := diagnosticFixtureCall(t, f, string(input)); !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatalf("followup target changed: %v", err)
	}
	if calls != 1 {
		t.Fatalf("diagnostic calls=%d", calls)
	}
}
