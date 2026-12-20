package workspaceagent_test

import (
	"context"
	"fmt"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

func TestSandboxDiagnosticQueriesInitialUnavailableKeepsPersistedDiagnosis(t *testing.T) {
	for _, scenario := range []string{"historical", "reclaimed", "forbidden"} {
		t.Run(scenario, func(t *testing.T) {
			f, bridge, delegate := newSandboxQueryFixture(t)
			delegate.authorize = func(context.Context, iam.Principal, sandboxdiagnostic.Request) (sandboxdiagnostic.Target, error) {
				if scenario == "forbidden" {
					return sandboxdiagnostic.Target{}, workspaceagent.ErrForbidden
				}
				return sandboxdiagnostic.Target{}, fmt.Errorf("no current site: %w", workspaceagent.ErrSandboxDiagnosticQueriesUnavailable)
			}
			calls := 0
			delegate.run = func(_ context.Context, _ iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
				calls++
				if request.Queries != nil || request.Target.Generation != 6 || request.Target.ExecutionGeneration != 2 || request.Target.WorkNodeID != "node-a" || request.Target.Attempt != 3 {
					t.Fatalf("persisted target was rebound: %+v", request.Target)
				}
				report := completedSandboxQueryReport(request)
				report.Evidence = []sandboxdiagnostic.Evidence{{Source: "persisted_task_state", Text: "saved evidence"}}
				report.Limitations = []string{"未进入原 Sandbox"}
				return report, nil
			}
			receipt, err := diagnosticFixtureCall(t, f, `{"question":"inspect","target":{"kind":"task","id":"task-a","generation":6,"executionGeneration":2,"workNodeId":"node-a","attempt":3}}`)
			if scenario == "forbidden" {
				if err == nil || calls != 0 {
					t.Fatalf("permission denial downgraded: calls=%d err=%v", calls, err)
				}
			} else if err != nil || calls != 1 || receipt.Status != "completed" || len(receipt.Evidence) != 1 || len(receipt.Limitations) != 1 {
				t.Fatalf("persisted diagnosis blocked: receipt=%+v calls=%d err=%v", receipt, calls, err)
			}
			if len(bridge.tools) != 0 || len(f.queryCalls) != 0 {
				t.Fatal("unavailable initial site exposed platform queries")
			}
		})
	}
}

func TestSandboxDiagnosticQueriesEstablishedGrantCannotFallBackAfterReclamation(t *testing.T) {
	f, bridge, delegate := newSandboxQueryFixture(t)
	unavailable := false
	delegate.authorize = func(context.Context, iam.Principal, sandboxdiagnostic.Request) (sandboxdiagnostic.Target, error) {
		if unavailable {
			return sandboxdiagnostic.Target{}, workspaceagent.ErrSandboxDiagnosticQueriesUnavailable
		}
		return delegate.target, nil
	}
	delegate.run = func(ctx context.Context, _ iam.Principal, request sandboxdiagnostic.Request) (sandboxdiagnostic.Report, error) {
		if request.Queries == nil {
			t.Fatal("initial live grant not established")
		}
		unavailable = true
		if output, err := executeSandboxQuery(ctx, t, f, bridge, "assistant_page_resource__v1", `{}`); err == nil || output != nil {
			t.Fatal("reclaimed grant remained callable")
		}
		return completedSandboxQueryReport(request), nil
	}
	if _, err := diagnosticFixtureCall(t, f, `{"question":"inspect","target":{"kind":"task","id":"task-a"}}`); err == nil || bridge.closed != 1 || len(f.queryCalls) != 0 {
		t.Fatalf("established grant fell back after reclamation: closed=%d calls=%v err=%v", bridge.closed, f.queryCalls, err)
	}
}
