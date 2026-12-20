package application

import (
	"context"
	"errors"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestPersonalRoleRuntimeRequiresOwnKeyBeforePreparingCapabilities(t *testing.T) {
	t.Parallel()
	gateway, admin := admissionRegistry(t)
	if _, err := gateway.SetPlatform(admin, llmgateway.SetPlatformCredentialRequest{GatewayID: "apigo", APIKey: "platform-only"}); err != nil {
		t.Fatal(err)
	}
	models, _ := workspaceagent.NewPlatformModelResolver(gateway)
	p := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{admissionWorkspace}}
	ctx := identity.WithPrincipal(t.Context(), p)
	called := 0
	preparer := managedRoleRuntimePreparer{models: models.Personal(), actionMode: func(context.Context, identity.Principal, string, string) (string, error) {
		return "smart_approval", nil
	}, capabilities: func(context.Context, identity.Principal, managedruntime.StartRequest) (capabilityprovisioner.Result, error) {
		called++
		return capabilityprovisioner.Result{Lock: sandbox.CapabilityLock{Version: sandbox.CapabilityLockVersion}}, nil
	}}
	recommendation := assetlibrary.ManagedModelRecommendation{GatewayID: "apigo", Model: "luna"}
	input := managedruntime.StartRequest{InvocationID: "invoke", Workspace: managedruntime.WorkspaceBinding{WorkspaceID: admissionWorkspace, ConversationID: "conversation"}, Definition: managedruntime.Definition{ReleaseID: "release", ReleaseDigest: "sha256:release", RolePrompt: "Review", DefaultModel: &recommendation}}
	if _, err := preparer.Prepare(t.Context(), p, input); !errors.Is(err, collaboration.ErrPersonalCredentialRequired) || called != 0 {
		t.Fatalf("missing key consumed capability or platform credential: %v calls=%d", err, called)
	}
	binding := collaboration.ExecutionBinding{GatewayID: "apigo", Model: "luna", RuntimeID: "codex"}
	if err := (executionBindingValidator{models: models}).validate(t.Context(), p, admissionWorkspace, binding); !errors.Is(err, collaboration.ErrPersonalCredentialRequired) {
		t.Fatalf("binding masked missing personal key: %v", err)
	}
	if err := (managedRoleModelValidator{models: models}).ValidateManagedRoleModel(t.Context(), p, recommendation, "codex"); err != nil {
		t.Fatalf("publishing metadata required a consumption key: %v", err)
	}
	if _, err := gateway.SetCurrent(ctx, llmgateway.SetCredentialRequest{GatewayID: "apigo", APIKey: "personal-only"}); err != nil {
		t.Fatal(err)
	}
	wire, err := preparer.Prepare(t.Context(), p, input)
	if err != nil || called != 1 || wire.Model.APIKey != "personal-only" {
		t.Fatalf("role did not receive the user's own key: %v calls=%d", err, called)
	}
}
