package application

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

func personalGuidanceModels(t *testing.T) (*llmgateway.Registry, *workspaceagent.PlatformModelResolver, identity.Principal) {
	t.Helper()
	gateway, admin := admissionRegistry(t)
	if _, err := gateway.SetPlatform(admin, llmgateway.SetPlatformCredentialRequest{GatewayID: "apigo", APIKey: "platform-only"}); err != nil {
		t.Fatal(err)
	}
	if _, err := gateway.SelectPlatformAgentModel(admin, llmgateway.SelectPlatformAgentModelRequest{GatewayID: "apigo", Model: "luna"}); err != nil {
		t.Fatal(err)
	}
	models, _ := workspaceagent.NewPlatformModelResolver(gateway)
	p := identity.Principal{SubjectID: "user-a", Status: identity.UserActive, WorkspaceIDs: []string{admissionWorkspace}}
	return gateway, models, p
}

func TestPersonalCredentialGuidanceSurvivesEmployeeAnalysis(t *testing.T) {
	t.Parallel()
	gateway, models, p := personalGuidanceModels(t)
	runtime := &platformAssistantRuntimeFixture{}
	analysis := employeeAnalysis{models: models.Personal(), runtime: runtime}
	if err := analysis.CheckPersonalCredential(t.Context(), p); !errors.Is(err, employee.ErrPersonalCredentialRequired) {
		t.Fatalf("background readiness inherited platform Key: %v", err)
	}
	_, err := analysis.Plan(t.Context(), p, employeelearning.PlanningRequest{WorkspaceID: admissionWorkspace, Intent: "培养员工"})
	if !errors.Is(err, employee.ErrPersonalCredentialRequired) || runtime.called {
		t.Fatalf("analysis lost credential reason: %v runtime-called=%v", err, runtime.called)
	}
	ctx := identity.WithPrincipal(t.Context(), p)
	if _, err = gateway.SetCurrent(ctx, llmgateway.SetCredentialRequest{GatewayID: "apigo", APIKey: "personal-only"}); err != nil {
		t.Fatal(err)
	}
	if err = analysis.CheckPersonalCredential(t.Context(), p); err != nil || runtime.called {
		t.Fatalf("readiness started a model: %v called=%v", err, runtime.called)
	}
	runtime.result.Text = `{"plans":[]}`
	if _, err = analysis.Plan(t.Context(), p, employeelearning.PlanningRequest{Intent: "培养员工"}); err != nil || runtime.request.APIKey != "personal-only" {
		t.Fatalf("configured analysis failed: %v", err)
	}
	if !errors.Is(employeeAnalysisFailure(context.Canceled), employee.ErrUnavailable) {
		t.Fatal("other dependency failures changed classification")
	}
}
