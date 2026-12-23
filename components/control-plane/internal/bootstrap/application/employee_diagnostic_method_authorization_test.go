package application

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnosticexecution"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
)

func TestDiagnosticLearningMethodRecheckReauthorizesOriginalExecutionSource(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"current revision", "archived actual revision", "dynamic", "original source revoked", "unknown method", "unknown revision", "changed source"} {
		t.Run(scenario, func(t *testing.T) {
			f := newDiagnosticLearningFlow(t)
			original, entry := f.candidate(t)
			method := fixedDiagnosticFlowMethod(f, entry)
			switch scenario {
			case "unknown method":
				method.ID = "foreign-method"
			case "unknown revision":
				method.Revision = strconv.FormatUint(entry.Revision+99, 10)
			case "changed source":
				method.Code += " // substituted source"
				method.SourceDigest = codemode.Digest(method.Code)
			}
			selected := &method
			if scenario == "dynamic" {
				selected = nil
			}
			next, record := f.execute(t, "reauthorization", "reauthorization-work", selected)
			request := diagnosticFlowRequest(t, record)
			request.Methods = []sandboxdiagnostic.ExecutableScript{method}
			if scenario == "archived actual revision" {
				f.feedback(next.DiagnosticExecutionID, true, 1)
				results, err := f.learning.ReconcileAdoptions(t.Context(), f.p, "root", next)
				if err != nil || len(results) != 1 || results[0].State != "applied" || results[0].Revision <= entry.Revision {
					t.Fatalf("method revision did not advance: %+v err=%v", results, err)
				}
			}
			if scenario == "original source revoked" {
				authorize := f.diagnostics.Authorize
				f.diagnostics.Authorize = func(ctx context.Context, scope diagnosticexecution.Scope) error {
					if scope.DelegationID == original.DiagnosticDelegationID {
						return diagnosticexecution.ErrDenied
					}
					return authorize(ctx, scope)
				}
				if err := f.diagnostics.Authorize(t.Context(), diagnosticexecution.ScopeOf(request)); err != nil {
					t.Fatalf("new execution itself must remain authorized: %v", err)
				}
			}
			provider := diagnosticLearningMethods{sources: f.sources, learning: f.learning}
			for _, phase := range []string{"accepted", "terminal"} {
				raw, digest, err := f.journal.Artifact(record.ID, phase)
				if err != nil {
					t.Fatal(err)
				}
				err = provider.Recheck(t.Context(), f.p, request, sandboxdiagnostic.ExecutionArtifact{ExecutionID: record.ID, Phase: phase, Digest: digest, Body: raw})
				switch scenario {
				case "current revision", "archived actual revision", "dynamic":
					if err != nil {
						t.Fatalf("valid %s method rejected: %v", phase, err)
					}
				case "changed source":
					if !errors.Is(err, employee.ErrRevisionConflict) {
						t.Fatalf("substituted source accepted in %s: %v", phase, err)
					}
				default:
					if err == nil {
						t.Fatalf("untrusted original method authorized in %s", phase)
					}
				}
			}
		})
	}
}
