package application

import (
	"context"
	"errors"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnostics"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
)

func TestSandboxDiagnosticFlowRechecksDevelopmentAfterTransport(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"development", "project"} {
		for _, outcome := range []string{"success", "transport error"} {
			for _, change := range []string{"generation", "reclaimed", "owner", "endpoint"} {
				t.Run(kind+"/"+outcome+"/"+change, func(t *testing.T) {
					service, development, resources, transport, p, request := newDiagnosticFlowFixture()
					request.Target.Kind = kind
					if kind == "project" {
						request.Target.ID = "project-a"
					}
					if outcome == "transport error" {
						transport.err = errors.New("transport failed")
					}
					transport.after = func() {
						switch change {
						case "generation":
							development.environment.Generation++
						case "reclaimed":
							development.environment.Ready = false
						case "owner":
							resources.foreign = true
						case "endpoint":
							development.changed = true
						}
					}
					report, err := service.DiagnoseSandbox(t.Context(), p, request)
					want := workspaceagent.ErrConflict
					if change == "owner" {
						want = workspaceagent.ErrForbidden
					}
					if !errors.Is(err, want) || report.DelegationID != "" || report.Text != "" || len(report.Evidence) != 0 || transport.calls != 1 || transport.request.Queries != nil {
						t.Fatalf("stale %s report published: report=%+v transport=%d err=%v", outcome, report, transport.calls, err)
					}
				})
			}
		}
	}
}

func TestSandboxDiagnosticFlowRechecksTaskWithoutQueriesAfterTransport(t *testing.T) {
	t.Parallel()
	for _, outcome := range []string{"success", "transport error"} {
		t.Run(outcome, func(t *testing.T) {
			service, _, _, transport, p, request := newDiagnosticFlowFixture()
			request.Target.Kind, request.Target.ID = "task", "task-a"
			reclaimed, resolves := false, 0
			service.Tasks = diagnosticTaskTargetFunc(func(_ context.Context, _ iam.Principal, target sandboxdiagnostic.Target) (sandboxdiagnostic.Target, diagnostics.Endpoint, []sandboxdiagnostic.Evidence, error) {
				resolves++
				target.Generation, target.ExecutionGeneration, target.WorkNodeID, target.Attempt = 4, 2, "node-a", 3
				evidence := []sandboxdiagnostic.Evidence{{Source: "persisted_task_state", Text: "saved state"}}
				if reclaimed {
					return target, diagnostics.Endpoint{}, evidence, nil
				}
				return target, diagnostics.Endpoint{ManagementURL: "http://10.0.0.8:8081", Identity: sandboxidentity.Identity{Kind: "task", ID: "task-a", Generation: 4}}, evidence, nil
			})
			transport.after = func() { reclaimed = true }
			if outcome == "transport error" {
				transport.err = errors.New("transport failed")
			}
			report, err := service.DiagnoseSandbox(t.Context(), p, request)
			if !errors.Is(err, workspaceagent.ErrConflict) || report.DelegationID != "" || report.Text != "" || len(report.Evidence) != 0 || transport.calls != 1 || resolves != 3 || transport.request.Queries != nil {
				t.Fatalf("reclaimed task report published: report=%+v transport=%d resolves=%d err=%v", report, transport.calls, resolves, err)
			}
		})
	}
}

func TestSandboxDiagnosticFlowUsesPersistedEvidenceForAutomation(t *testing.T) {
	t.Parallel()
	service, _, _, transport, p, request := newDiagnosticFlowFixture()
	run := automation.Run{ID: "run-a", WorkspaceID: "workspace-a", CreatedBy: p.SubjectID, Status: "running", RuntimeGeneration: 4, ExecutionGeneration: 2,
		Nodes: []automation.NodeResult{{ID: "node-a", AttemptID: "attempt-a", Generation: 2, Status: "running"}}}
	service.Automation = &agentsservice.Service{
		Store: diagnosticTraceStore{diagnosticRunStore: diagnosticRunStore{run: run}},
	}
	request.Target = sandboxdiagnostic.Target{Kind: "automation", ID: "run-a", WorkspaceID: "workspace-a"}
	report, err := service.DiagnoseSandbox(t.Context(), p, request)
	if err != nil || report.Status != "completed" || len(report.Evidence) == 0 || transport.calls != 0 {
		t.Fatalf("persisted automation diagnostic failed: report=%+v transport=%d err=%v", report, transport.calls, err)
	}
}

func TestSandboxDiagnosticFlowCancellationPrecedesChangedTargetRecheck(t *testing.T) {
	t.Parallel()
	service, development, resources, transport, p, request := newDiagnosticFlowFixture()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	transport.cancel = cancel
	transport.after = func() { resources.foreign = true }
	report, err := service.DiagnoseSandbox(ctx, p, request)
	if !errors.Is(err, context.Canceled) || report.DelegationID != "" || transport.calls != 1 || development.calls != 2 {
		t.Fatalf("target recheck replaced cancellation: report=%+v calls=%d err=%v", report, development.calls, err)
	}
}
