package application

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

func TestTaskPlanningUsesSelectedPersonalKeyWithoutPlatformOrUnrelatedDefaultKey(t *testing.T) {
	t.Parallel()
	gateway, admin := admissionRegistry(t)
	if _, err := gateway.SetPlatform(admin, llmgateway.SetPlatformCredentialRequest{GatewayID: "apigo", APIKey: "platform-only"}); err != nil {
		t.Fatal(err)
	}
	if _, err := gateway.SelectPlatformAgentModel(admin, llmgateway.SelectPlatformAgentModelRequest{GatewayID: "apigo", Model: "luna"}); err != nil {
		t.Fatal(err)
	}
	models, _ := workspaceagent.NewPlatformModelResolver(gateway)
	p := identity.Principal{SubjectID: "user-a", Status: identity.UserActive, WorkspaceIDs: []string{admissionWorkspace}}
	user := identity.WithPrincipal(t.Context(), p)
	ctx := withTaskPlanningModel(user, llmgateway.ModelRef{GatewayID: "apigo", Model: "luna"})
	resolve := personalPlanningModels(models)
	if _, err := resolve(ctx); !errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
		t.Fatalf("platform Key admitted task planning: %v", err)
	}
	if _, err := gateway.SetCurrent(user, llmgateway.SetCredentialRequest{GatewayID: "apigo", APIKey: "personal-only"}); err != nil {
		t.Fatal(err)
	}
	if _, err := gateway.DeletePlatform(admin, llmgateway.DeletePlatformCredentialRequest{GatewayID: "apigo", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if model, err := resolve(ctx); err != nil || model.APIKey != "personal-only" {
		t.Fatalf("planning required platform Key: %v", err)
	}
	selected, _ := workspaceagent.NewPlatformModelResolver(unavailablePlanningDefault{gateway})
	resolve = personalPlanningModels(selected)
	if model, err := resolve(ctx); err != nil || model.APIKey != "personal-only" {
		t.Fatalf("task selection replaced by unrelated default: %v", err)
	}
	if _, err := resolve(user); !errors.Is(err, llmgateway.ErrSecretUnavailable) {
		t.Fatalf("internal default planning inherited platform key: %v", err)
	}
	if _, err := gateway.DeleteCurrent(user, llmgateway.DeleteCredentialRequest{GatewayID: "apigo", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := resolve(ctx); !errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
		t.Fatalf("revoked planning Key lost reason: %v", err)
	}
}

type unavailablePlanningDefault struct{ *llmgateway.Registry }

func (unavailablePlanningDefault) DefaultModelReference(context.Context) (llmgateway.ModelRef, error) {
	return llmgateway.ModelRef{}, llmgateway.ErrSecretUnavailable
}
