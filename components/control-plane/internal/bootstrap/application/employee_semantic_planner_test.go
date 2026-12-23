package application

import (
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
)

func TestEmployeeAnalysisUsesAuthorizedMaterialsWithoutTools(t *testing.T) {
	t.Parallel()
	runtime := &platformAssistantRuntimeFixture{result: agentruntime.RuntimeResult{Text: `{"plans":[]}`}}
	a := employeeAnalysis{runtime: runtime, models: platformAssistantModelsFixture{model: modelconfig.FrozenModel{Model: "configured-model", APIKey: "secret-key"}}}
	p := iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}
	plans, err := a.Plan(t.Context(), p, employeelearning.PlanningRequest{WorkspaceID: "ws", Intent: "培养发布检查员工"})
	if err != nil || len(plans) != 0 {
		t.Fatalf("plans=%+v err=%v", plans, err)
	}
	r := runtime.request
	if r.WorkspaceID != "ws" || r.Model != "configured-model" || len(r.AdditionalTools) != 0 || len(r.ToolDefinitions) != 0 || r.ToolExecutor != nil || r.Budget.MaxModelCalls != 1 || r.Budget.MaxToolCalls != 0 {
		t.Fatalf("unexpected analysis request: tools=%d calls=%d", len(r.AdditionalTools), r.Budget.MaxModelCalls)
	}
	runtime.called = false
	_, err = a.Plan(t.Context(), p, employeelearning.PlanningRequest{WorkspaceID: "other", Intent: "private"})
	if !errors.Is(err, employee.ErrForbidden) || runtime.called {
		t.Fatalf("unauthorized err=%v called=%v", err, runtime.called)
	}
}

func TestEmployeeAnalysisRejectsMalformedAmbiguousOrSecretOutput(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"null", `{}`, `{"entryId":null}`, `{"entryId":"x","grant":true}`, `{"entryId":"x"} {"entryId":"y"}`, "```json\n{}\n```", `{"entryId":"secret-key"}`} {
		t.Run(raw, func(t *testing.T) {
			runtime := &platformAssistantRuntimeFixture{result: agentruntime.RuntimeResult{Text: raw}}
			a := employeeAnalysis{runtime: runtime, models: platformAssistantModelsFixture{model: modelconfig.FrozenModel{APIKey: "secret-key"}}}
			_, err := a.Plan(t.Context(), iam.Principal{SubjectID: "owner", Status: iam.UserActive}, employeelearning.PlanningRequest{Intent: "method"})
			if !errors.Is(err, employee.ErrInvalid) {
				t.Fatalf("err=%v", err)
			}
		})
	}
}

func TestEmployeePlanningFailureDoesNotFabricateEmptySuccess(t *testing.T) {
	t.Parallel()
	runtime := &platformAssistantRuntimeFixture{err: errors.New("provider failed")}
	a := employeeAnalysis{runtime: runtime, models: platformAssistantModelsFixture{}}
	_, err := a.Plan(t.Context(), iam.Principal{SubjectID: "owner", Status: iam.UserActive}, employeelearning.PlanningRequest{Intent: "培养员工"})
	if !errors.Is(err, employee.ErrUnavailable) {
		t.Fatalf("err=%v", err)
	}
}

func TestEmployeeFormationNewEmployeePreservesActualIntentAndConstraint(t *testing.T) {
	t.Parallel()
	runtime := &platformAssistantRuntimeFixture{result: agentruntime.RuntimeResult{Text: `{"plans":[{"name":"检查员","responsibility":"检查发布结果","experienceKeys":["root/method"],"methodGroups":[["root/method"]],"outputKind":"employee"}]}`}}
	a := employeeAnalysis{runtime: runtime, models: platformAssistantModelsFixture{model: modelconfig.FrozenModel{Model: "personal-model", APIKey: "personal-test-key"}}}
	p := iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}
	_, err := a.Plan(t.Context(), p, employeelearning.PlanningRequest{WorkspaceID: "ws", Intent: "检查发布结果", NewEmployee: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(runtime.request.UserMessage, `"intent":"检查发布结果"`) || !strings.Contains(runtime.request.UserMessage, `"newEmployee":true`) || !strings.Contains(runtime.request.SystemPrompt, "即使只有一个方法也必须 outputKind=employee") {
		t.Fatalf("creation intent or constraint lost: %+v", runtime.request)
	}
}
