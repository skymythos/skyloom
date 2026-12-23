package application

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnostics"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

func TestSandboxDiagnosticQueriesResolveCurrentTargetWithoutPinnedGenerations(t *testing.T) {
	t.Parallel()
	service, _, _, _, p, request := newDiagnosticFlowFixture()
	request.Target = sandboxdiagnostic.Target{Kind: "task", ID: "task-a", WorkspaceID: "workspace-a", WorkNodeID: "node-a", Attempt: 4}
	current := request.Target
	current.OwnerID, current.Generation, current.ExecutionGeneration = p.SubjectID, 7, 3
	service.Tasks = diagnosticTaskTargetFunc(func(ctx context.Context, caller iam.Principal, target sandboxdiagnostic.Target) (sandboxdiagnostic.Target, diagnostics.Endpoint, []sandboxdiagnostic.Evidence, error) {
		identity, ok := iam.PrincipalFromContext(ctx)
		if !ok || identity.SubjectID != p.SubjectID || caller.SubjectID != p.SubjectID || target.OwnerID != p.SubjectID || target.Generation != 0 || target.ExecutionGeneration != 0 || target.Attempt != 0 || target.WorkNodeID != "node-a" {
			t.Fatalf("current target was not resolved independently: %+v", target)
		}
		return current, diagnostics.Endpoint{ManagementURL: "http://diagnostic.invalid"}, nil, nil
	})
	frozen, err := service.AuthorizeDiagnosticQueries(t.Context(), p, request)
	if err != nil || frozen != current {
		t.Fatalf("frozen=%+v err=%v", frozen, err)
	}
	request.Target = frozen
	if checked, err := service.AuthorizeDiagnosticQueries(t.Context(), p, request); err != nil || checked != frozen {
		t.Fatalf("unchanged target rejected: %+v %v", checked, err)
	}
	for _, scenario := range []string{"runtime", "execution", "attempt", "node"} {
		t.Run(scenario, func(t *testing.T) {
			changed := current
			switch scenario {
			case "runtime":
				changed.Generation++
			case "execution":
				changed.ExecutionGeneration++
			case "attempt":
				changed.Attempt++
			case "node":
				changed.WorkNodeID = "node-b"
			}
			service.Tasks = diagnosticTaskTargetFunc(func(context.Context, iam.Principal, sandboxdiagnostic.Target) (sandboxdiagnostic.Target, diagnostics.Endpoint, []sandboxdiagnostic.Evidence, error) {
				return changed, diagnostics.Endpoint{ManagementURL: "http://diagnostic.invalid"}, nil, nil
			})
			if _, err := service.AuthorizeDiagnosticQueries(t.Context(), p, request); !errors.Is(err, workspaceagent.ErrSandboxDiagnosticQueriesUnavailable) {
				t.Fatalf("changed target accepted: %v", err)
			}
		})
	}
}

func TestSandboxDiagnosticQueryAuthorizationRejectsScopeAndResolverFailures(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"foreign user", "foreign workspace", "non task", "resolver", "unconfigured", "unknown generations", "missing node", "canceled"} {
		t.Run(scenario, func(t *testing.T) {
			service, _, _, _, p, request := newDiagnosticFlowFixture()
			request.Target = sandboxdiagnostic.Target{Kind: "task", ID: "task-a", WorkspaceID: "workspace-a"}
			calls := 0
			service.Tasks = diagnosticTaskTargetFunc(func(_ context.Context, _ iam.Principal, target sandboxdiagnostic.Target) (sandboxdiagnostic.Target, diagnostics.Endpoint, []sandboxdiagnostic.Evidence, error) {
				calls++
				if scenario == "resolver" {
					return target, diagnostics.Endpoint{}, nil, workspaceagent.ErrNotFound
				}
				if scenario == "missing node" {
					target.Generation, target.ExecutionGeneration = 7, 3
				}
				return target, diagnostics.Endpoint{ManagementURL: "http://diagnostic.invalid"}, nil, nil
			})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			want := workspaceagent.ErrForbidden
			switch scenario {
			case "foreign user":
				request.UserID = "other"
			case "foreign workspace":
				request.Target.WorkspaceID = "other"
			case "non task":
				request.Target.Kind = "development"
			case "resolver":
				want = workspaceagent.ErrNotFound
			case "unconfigured":
				service.Tasks, want = nil, workspaceagent.ErrCapabilityUnavailable
			case "unknown generations":
				want = workspaceagent.ErrSandboxDiagnosticQueriesUnavailable
			case "missing node":
				request.Target.WorkNodeID = "missing"
				want = workspaceagent.ErrSandboxDiagnosticQueriesUnavailable
			case "canceled":
				cancel()
				want = context.Canceled
			}
			if _, err := service.AuthorizeDiagnosticQueries(ctx, p, request); !errors.Is(err, want) {
				t.Fatalf("scope accepted: %v want %v", err, want)
			}
			if errors.Is(want, workspaceagent.ErrForbidden) && calls != 0 {
				t.Fatal("unauthorized target resolved")
			}
		})
	}
}
