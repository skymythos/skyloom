package application

import (
	"context"
	"errors"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnostics"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

func TestSandboxDiagnosticQueriesHistoricalOrReclaimedTargetKeepsPersistedDiagnosis(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"historical runtime", "historical execution", "historical attempt", "reclaimed", "unknown runtime", "unknown execution"} {
		t.Run(scenario, func(t *testing.T) {
			service, _, _, transport, p, request := newDiagnosticFlowFixture()
			current := sandboxdiagnostic.Target{Kind: "task", ID: "task-a", WorkspaceID: "workspace-a", OwnerID: p.SubjectID, Generation: 7, ExecutionGeneration: 3, WorkNodeID: "node-a", Attempt: 4}
			request.Target = current
			switch scenario {
			case "historical runtime":
				request.Target.Generation--
			case "historical execution":
				request.Target.ExecutionGeneration--
			case "historical attempt":
				request.Target.Attempt--
			case "unknown runtime":
				current.Generation, request.Target.Generation = 0, 0
			case "unknown execution":
				current.ExecutionGeneration, request.Target.ExecutionGeneration = 0, 0
			}
			evidence := []sandboxdiagnostic.Evidence{{Source: "persisted_task_state", Text: "saved task evidence"}}
			service.Tasks = diagnosticTaskTargetFunc(func(_ context.Context, _ iam.Principal, target sandboxdiagnostic.Target) (sandboxdiagnostic.Target, diagnostics.Endpoint, []sandboxdiagnostic.Evidence, error) {
				if target.Generation == 0 && target.ExecutionGeneration == 0 && target.Attempt == 0 {
					endpoint := diagnostics.Endpoint{ManagementURL: "http://diagnostic.invalid"}
					if scenario == "reclaimed" {
						endpoint = diagnostics.Endpoint{}
					}
					return current, endpoint, evidence, nil
				}
				// 对显式历史/回收目标保留原范围并仅返回存量证据，与 Task 解析合同一致。
				return target, diagnostics.Endpoint{}, evidence, nil
			})
			if _, err := service.AuthorizeDiagnosticQueries(t.Context(), p, request); !errors.Is(err, workspaceagent.ErrSandboxDiagnosticQueriesUnavailable) {
				t.Fatalf("missing live grant was not distinguished: %v", err)
			}
			report, err := service.DiagnoseSandbox(t.Context(), p, request)
			if err != nil || report.Status != "completed" || report.Target != request.Target || len(report.Evidence) != 1 || !strings.Contains(report.Text, "未进入原 Sandbox") || transport.calls != 0 || service.Models.(*diagnosticModelFixture).calls != 0 {
				t.Fatalf("persisted diagnosis lost: report=%+v transport=%d err=%v", report, transport.calls, err)
			}
		})
	}
}
