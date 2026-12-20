package application

import (
	"context"
	"errors"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestWorkspaceCredentialFallbackAcrossEmployeeAndRoleEntrypoints(t *testing.T) {
	t.Parallel()
	gateway, models, member := personalGuidanceModels(t)
	wsAdmin := identity.WithPrincipal(t.Context(), identity.Principal{
		SubjectID: "ws-admin",
		Roles:     []identity.Role{identity.RoleWorkspaceAdmin},
		Memberships: []identity.Membership{
			{WorkspaceID: admissionWorkspace, Role: identity.WorkspaceAdmin},
		},
	})
	if _, err := gateway.SetWorkspace(wsAdmin, llmgateway.SetWorkspaceCredentialRequest{
		WorkspaceID: admissionWorkspace, GatewayID: "apigo", APIKey: "ws-shared-secret",
	}); err != nil {
		t.Fatal(err)
	}

	// 1. 员工分析 / 培养规划在携带工作区上下文时可直接使用工作区共享凭据。
	runtime := &platformAssistantRuntimeFixture{}
	runtime.result.Text = `{"plans":[]}`
	analysis := employeeAnalysis{models: models.Personal(), runtime: runtime}
	if _, err := analysis.Plan(t.Context(), member, employeelearning.PlanningRequest{WorkspaceID: admissionWorkspace, Intent: "培养员工"}); err != nil {
		t.Fatalf("employeeAnalysis.Plan with workspace fallback failed: %v", err)
	}
	if runtime.request.APIKey != "ws-shared-secret" {
		t.Fatalf("employeeAnalysis APIKey = %q, want ws-shared-secret", runtime.request.APIKey)
	}
	if err := analysis.CheckPersonalCredential(llmgateway.WithWorkspaceModelScope(t.Context(), admissionWorkspace), member); err != nil {
		t.Fatalf("CheckPersonalCredential with workspace scope failed: %v", err)
	}

	// 2. 员工预览使用工作区共享凭据执行。
	preview := employeePreview{runtime: runtime, models: models.Personal()}
	runtime.result.Text = "预览成功"
	previewReq := previewTestRequest()
	previewReq.WorkspaceID = admissionWorkspace
	previewReq.Configuration.Capabilities = nil
	previewReq.Configuration.DefaultModel = &employee.ModelRef{GatewayID: "apigo", Model: "luna"}
	result, err := preview.Preview(t.Context(), member, previewReq)
	if err != nil || result.Output != "预览成功" {
		t.Fatalf("employeePreview with workspace fallback = %+v, %v", result, err)
	}

	// 3. ManagedRoleRuntimePreparer 在成员无个人 Key 时使用工作区共享凭据。
	preparer := managedRoleRuntimePreparer{
		models: models.Personal(),
		actionMode: func(context.Context, identity.Principal, string, string) (string, error) {
			return "smart_approval", nil
		},
		capabilities: func(context.Context, identity.Principal, managedruntime.StartRequest) (capabilityprovisioner.Result, error) {
			return capabilityprovisioner.Result{Lock: sandbox.CapabilityLock{Version: sandbox.CapabilityLockVersion}}, nil
		},
	}
	recommendation := assetlibrary.ManagedModelRecommendation{GatewayID: "apigo", Model: "luna"}
	startReq := managedruntime.StartRequest{
		InvocationID: "invoke-ws",
		Workspace:    managedruntime.WorkspaceBinding{WorkspaceID: admissionWorkspace, ConversationID: "conv-ws"},
		Definition:   managedruntime.Definition{ReleaseID: "release", ReleaseDigest: "sha256:release", RolePrompt: "Review", DefaultModel: &recommendation},
	}
	prepared, err := preparer.Prepare(t.Context(), member, startReq)
	if err != nil || prepared.Model.APIKey != "ws-shared-secret" {
		t.Fatalf("managedRoleRuntimePreparer with workspace fallback = %+v, %v", prepared.Model, err)
	}

	// 4. employeeWorkNodeResolver 在工作区范围内解析模型时使用工作区共享凭据。
	f := newWorkNodeResolverFixture()
	f.principal = member
	f.resolver.models = models
	lock, _, err := f.resolver.model(llmgateway.WithWorkspaceModelScope(identity.WithPrincipal(t.Context(), member), admissionWorkspace), &assetlibrary.ManagedRoleSpec{
		DefaultModel: &recommendation,
	})
	if err != nil || lock.CredentialWorkspaceID != admissionWorkspace || lock.CredentialUserID != member.SubjectID {
		t.Fatalf("employeeWorkNodeResolver.model = %+v, %v", lock, err)
	}
	if _, _, err := f.resolver.model(identity.WithPrincipal(t.Context(), member), &assetlibrary.ManagedRoleSpec{DefaultModel: &recommendation}); !errors.Is(err, employee.ErrPersonalCredentialRequired) {
		t.Fatalf("expected ErrPersonalCredentialRequired without workspace scope, got %v", err)
	}
}
