package application

import (
	"context"
	"errors"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

type roleMappingModels struct {
	failure error
	caller  string
}

func (m *roleMappingModels) LockModelExecution(ctx context.Context, model *workspaceagent.ModelRef) (workspaceagent.ModelExecution, error) {
	principal, _ := identity.PrincipalFromContext(ctx)
	m.caller = principal.SubjectID
	return workspaceagent.ModelExecution{RuntimeID: "pi", Model: workspaceagent.ModelLock{GatewayID: model.GatewayID, LogicalModel: model.Model}}, m.failure
}

func TestRoleModelExecutionBindingPreservesIdentityAndFailure(t *testing.T) {
	t.Parallel()
	models := &roleMappingModels{}
	resolver := roleModelExecutionBinding{models: models}
	p := identity.Principal{SubjectID: "member-owner"}
	model := assetlibrary.ManagedModelRecommendation{GatewayID: "agent-models", Model: "reviewer"}
	binding, err := resolver.resolve(t.Context(), p, "workspace", model)
	if err != nil || models.caller != p.SubjectID || binding.RuntimeID != "pi" || binding.Model != "reviewer" {
		t.Fatalf("binding=%+v caller=%s err=%v", binding, models.caller, err)
	}
	for _, failure := range []error{workspaceagent.ErrPersonalCredentialUnavailable, workspaceagent.ErrModelRuntimeUnconfigured, workspaceagent.ErrModelRuntimeUnavailable} {
		models.failure = failure
		_, err = resolver.resolve(t.Context(), p, "workspace", model)
		want := failure
		if errors.Is(failure, workspaceagent.ErrPersonalCredentialUnavailable) {
			want = collaboration.ErrPersonalCredentialRequired
		}
		if !errors.Is(err, want) {
			t.Fatalf("failure=%v err=%v", failure, err)
		}
	}
}

func TestDefaultRoleExecutionUsesModelProtocolsAndPreservesConfigurationError(t *testing.T) {
	t.Parallel()
	gateway, models, p := personalGuidanceModels(t)
	ctx := identity.WithPrincipal(t.Context(), p)
	if _, err := gateway.SetCurrent(ctx, llmgateway.SetCredentialRequest{GatewayID: "apigo", APIKey: "personal"}); err != nil {
		t.Fatal(err)
	}
	preparer := managedRoleRuntimePreparer{models: models.Personal()}
	input := managedruntime.StartRequest{Definition: managedruntime.Definition{DefaultModel: &assetlibrary.ManagedModelRecommendation{GatewayID: "apigo", Model: "luna"}}}
	lock, binding, err := preparer.defaultModelExecution(ctx, input)
	if err != nil || lock.CredentialUserID != p.SubjectID || binding.RuntimeID != "codex" || binding.Model != "luna" {
		t.Fatalf("lock=%+v binding=%+v err=%v", lock, binding, err)
	}
	if !errors.Is(managedModelExecutionError(workspaceagent.ErrModelRuntimeUnconfigured), workspaceagent.ErrModelRuntimeUnconfigured) || !errors.Is(managedModelExecutionError(errors.New("dependency")), managedruntime.ErrUnavailable) {
		t.Fatal("error classification changed")
	}
}
