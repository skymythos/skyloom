package application

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	diagnostics "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnostics"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
)

type diagnosticTaskTargetFunc func(context.Context, iam.Principal, sandboxdiagnostic.Target) (sandboxdiagnostic.Target, diagnostics.Endpoint, []sandboxdiagnostic.Evidence, error)

func (f diagnosticTaskTargetFunc) DiagnosticTarget(ctx context.Context, p iam.Principal, target sandboxdiagnostic.Target) (sandboxdiagnostic.Target, diagnostics.Endpoint, []sandboxdiagnostic.Evidence, error) {
	return f(ctx, p, target)
}

func TestSandboxDiagnosticTaskDispatchKeepsAuthoritativeScopeAndEvidence(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"live", "saved", "forbidden", "unconfigured"} {
		t.Run(scenario, func(t *testing.T) {
			service, _, _, transport, p, request := newDiagnosticFlowFixture()
			request.Target.Kind, request.Target.ID = "task", "task-a"
			calls := 0
			service.Tasks = diagnosticTaskTargetFunc(func(ctx context.Context, caller iam.Principal, target sandboxdiagnostic.Target) (sandboxdiagnostic.Target, diagnostics.Endpoint, []sandboxdiagnostic.Evidence, error) {
				calls++
				if caller.SubjectID != p.SubjectID || target.OwnerID != p.SubjectID || target.ID != "task-a" {
					t.Fatal("task target identity not bound")
				}
				if err := ctx.Err(); err != nil {
					return target, diagnostics.Endpoint{}, nil, err
				}
				if scenario == "forbidden" {
					return target, diagnostics.Endpoint{}, nil, workspaceagent.ErrForbidden
				}
				target.Generation, target.ExecutionGeneration, target.WorkNodeID, target.Attempt = 4, 2, "node-a", 3
				evidence := []sandboxdiagnostic.Evidence{{Source: "persisted_task_state", Text: "saved state"}}
				endpoint := diagnostics.Endpoint{}
				if scenario == "live" {
					endpoint = diagnostics.Endpoint{ManagementURL: "http://10.0.0.8:8081", Identity: sandboxidentity.Identity{Kind: "task", ID: "task-a", Generation: 4}}
				}
				return target, endpoint, evidence, nil
			})
			if scenario == "unconfigured" {
				service.Tasks = nil
			}
			report, err := service.DiagnoseSandbox(t.Context(), p, request)
			switch scenario {
			case "forbidden":
				if !errors.Is(err, workspaceagent.ErrForbidden) || transport.calls != 0 {
					t.Fatalf("err=%v calls=%d", err, transport.calls)
				}
			case "unconfigured":
				if !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) || calls != 0 {
					t.Fatalf("err=%v calls=%d", err, calls)
				}
			default:
				if err != nil || len(report.Evidence) != 1 || report.Target.WorkNodeID != "node-a" || report.Target.Attempt != 3 || report.Target.ExecutionGeneration != 2 {
					t.Fatalf("report=%+v err=%v", report, err)
				}
				if scenario == "live" && (transport.calls != 1 || calls != 3) {
					t.Fatalf("live calls=%d resolve=%d", transport.calls, calls)
				}
				if scenario == "saved" && (transport.calls != 0 || calls != 1) {
					t.Fatalf("saved calls=%d resolve=%d", transport.calls, calls)
				}
			}
		})
	}
}
