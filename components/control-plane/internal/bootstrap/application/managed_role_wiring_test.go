package application

import (
	"context"
	"errors"
	"testing"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type managedRoleModelFixture struct {
	lock, resolved int
	err            error
	selected       *workspaceagent.ModelRef
	runtimeID      string
}

func (fixture *managedRoleModelFixture) Lock(context.Context) (workspaceagent.ModelLock, error) {
	fixture.lock++
	if fixture.err != nil {
		return workspaceagent.ModelLock{}, fixture.err
	}
	return workspaceagent.ModelLock{GatewayID: "gateway", GatewayRevision: 2, CredentialRevision: 3, LogicalModel: "chat", ProviderID: "provider", ModelID: "model", ContextWindowTokens: 200000, Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://model.example/v1"}, nil
}

func (fixture *managedRoleModelFixture) LockModel(_ context.Context, reference workspaceagent.ModelRef, runtimeID string) (workspaceagent.ModelLock, error) {
	fixture.selected, fixture.runtimeID = &reference, runtimeID
	return fixture.Lock(context.Background())
}

func (fixture *managedRoleModelFixture) LockModelExecution(ctx context.Context, ref *workspaceagent.ModelRef) (workspaceagent.ModelExecution, error) {
	lock, err := fixture.LockModel(ctx, *ref, "codex")
	return workspaceagent.ModelExecution{RuntimeID: "codex", Model: lock}, err
}

func (fixture *managedRoleModelFixture) Resolve(context.Context, workspaceagent.ModelLock) (modelconfig.FrozenModel, error) {
	fixture.resolved++
	if fixture.err != nil {
		return modelconfig.FrozenModel{}, fixture.err
	}
	return modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://model.example/v1", APIKey: "private-key", Model: "model", Capabilities: modelv1.Capabilities{ContextWindowTokens: 200000}}, nil
}

func TestManagedRoleRuntimePreparerLocksCurrentModelAndKeepsSecretsTransient(t *testing.T) {
	t.Parallel()
	models := &managedRoleModelFixture{}
	called := 0
	preparer := managedRoleRuntimePreparer{models: models, capabilities: func(_ context.Context, principal identity.Principal, input managedruntime.StartRequest) (capabilityprovisioner.Result, error) {
		called++
		if principal.SubjectID != "user" || input.Workspace.WorkspaceID != "workspace" {
			return capabilityprovisioner.Result{}, errors.New("bad capability context")
		}
		return capabilityprovisioner.Result{Lock: sandbox.CapabilityLock{Version: sandbox.CapabilityLockVersion}, MCPSecrets: map[string]sandbox.SecretMaterial{"remote": {"FUSION_MCP_EGRESS_TOKEN": []byte("private-token")}}}, nil
	}}
	input := managedruntime.StartRequest{InvocationID: "invoke", SessionID: "session", TurnID: "turn", Workspace: managedruntime.WorkspaceBinding{WorkspaceID: "workspace", ConversationID: "conversation"}, Definition: managedruntime.Definition{ReleaseID: "release", ReleaseDigest: "sha256:release", RolePrompt: "Review"}, Instruction: "Check"}
	wire, err := preparer.Prepare(t.Context(), identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}, input)
	if err != nil || models.lock != 1 || models.resolved != 1 || called != 1 || wire.Model.APIKey != "private-key" || wire.Model.ContextWindowTokens != 200000 || wire.MCPSecrets["remote"]["FUSION_MCP_EGRESS_TOKEN"] != "private-token" {
		t.Fatalf("prepared wire=%#v calls=%d/%d/%d err=%v", wire, models.lock, models.resolved, called, err)
	}
	if len(wire.Capabilities.Skills) != 0 {
		t.Fatalf("unexpected capability projection: %#v", wire.Capabilities)
	}
}

func TestManagedRoleRuntimePreparerPropagatesActionModeWithoutExecutionBinding(t *testing.T) {
	t.Parallel()
	models := &managedRoleModelFixture{}
	preparer := managedRoleRuntimePreparer{
		models: models,
		actionMode: func(_ context.Context, _ identity.Principal, ws, conv string) (string, error) {
			if ws != "workspace" || conv != "conversation" {
				return "", errors.New("unexpected workspace or conversation")
			}
			return "automatic", nil
		},
		capabilities: func(context.Context, identity.Principal, managedruntime.StartRequest) (capabilityprovisioner.Result, error) {
			return capabilityprovisioner.Result{Lock: sandbox.CapabilityLock{Version: sandbox.CapabilityLockVersion}}, nil
		},
	}
	input := managedruntime.StartRequest{
		InvocationID: "invoke",
		SessionID:    "session",
		TurnID:       "turn",
		Workspace:    managedruntime.WorkspaceBinding{WorkspaceID: "workspace", ConversationID: "conversation"},
		Definition:   managedruntime.Definition{ReleaseID: "release", ReleaseDigest: "sha256:release", RolePrompt: "Review"},
		Instruction:  "Check",
	}
	wire, err := preparer.Prepare(t.Context(), identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}, input)
	if err != nil || wire.ActionMode != "automatic" {
		t.Fatalf("wire.ActionMode = %q, err = %v", wire.ActionMode, err)
	}
}

func TestManagedRoleRuntimePreparerDoesNotPrepareCapabilitiesWhenModelUnavailable(t *testing.T) {
	t.Parallel()
	models := &managedRoleModelFixture{err: errors.New("gateway down")}
	called := 0
	preparer := managedRoleRuntimePreparer{models: models, capabilities: func(context.Context, identity.Principal, managedruntime.StartRequest) (capabilityprovisioner.Result, error) {
		called++
		return capabilityprovisioner.Result{}, nil
	}}
	_, err := preparer.Prepare(t.Context(), identity.Principal{SubjectID: "user"}, managedruntime.StartRequest{})
	if !errors.Is(err, managedruntime.ErrUnavailable) || called != 0 {
		t.Fatalf("model failure err=%v capability calls=%d", err, called)
	}
}

func TestManagedRoleRuntimePreparerUsesMappedDefaultModel(t *testing.T) {
	t.Parallel()
	models := &managedRoleModelFixture{}
	preparer := managedRoleRuntimePreparer{models: models, actionMode: func(context.Context, identity.Principal, string, string) (string, error) {
		return "smart_approval", nil
	}, capabilities: func(context.Context, identity.Principal, managedruntime.StartRequest) (capabilityprovisioner.Result, error) {
		return capabilityprovisioner.Result{Lock: sandbox.CapabilityLock{Version: sandbox.CapabilityLockVersion}}, nil
	}}
	input := managedruntime.StartRequest{InvocationID: "invoke", Workspace: managedruntime.WorkspaceBinding{WorkspaceID: "workspace", ConversationID: "conversation"}, Definition: managedruntime.Definition{ReleaseID: "release", ReleaseDigest: "sha256:release", RolePrompt: "Review", DefaultModel: &assetlibrary.ManagedModelRecommendation{GatewayID: "recommended", Model: "reasoning"}}, Instruction: "Check"}
	if _, err := preparer.Prepare(t.Context(), identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}, input); err != nil {
		t.Fatal(err)
	}
	if models.selected == nil || *models.selected != (workspaceagent.ModelRef{GatewayID: "recommended", Model: "reasoning"}) || models.runtimeID != "codex" {
		t.Fatalf("selected = %#v runtime=%q", models.selected, models.runtimeID)
	}
}

func TestManagedRoleRuntimePreparerPropagatesAutomaticActionMode(t *testing.T) {
	t.Parallel()
	models := &managedRoleModelFixture{}
	preparer := managedRoleRuntimePreparer{
		models: models,
		actionMode: func(_ context.Context, _ identity.Principal, workspaceID, conversationID string) (string, error) {
			if workspaceID != "workspace" || conversationID != "conversation" {
				return "", errors.New("unexpected conversation lookup")
			}
			return "automatic", nil
		},
		capabilities: func(context.Context, identity.Principal, managedruntime.StartRequest) (capabilityprovisioner.Result, error) {
			return capabilityprovisioner.Result{Lock: sandbox.CapabilityLock{Version: sandbox.CapabilityLockVersion}}, nil
		},
	}
	input := managedruntime.StartRequest{
		InvocationID:     "invoke",
		Workspace:        managedruntime.WorkspaceBinding{WorkspaceID: "workspace", ConversationID: "conversation"},
		Definition:       managedruntime.Definition{ReleaseID: "release", ReleaseDigest: "sha256:release", RolePrompt: "Review"},
		ExecutionBinding: &collaboration.ExecutionBinding{RuntimeID: "claude", GatewayID: "gateway", Model: "chat"},
		Instruction:      "查询用户数",
	}
	wire, err := preparer.Prepare(t.Context(), identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"workspace"}}, input)
	if err != nil {
		t.Fatal(err)
	}
	if wire.ActionMode != "automatic" || wire.RuntimeID != "claude" {
		t.Fatalf("wire = {ActionMode:%q RuntimeID:%q}, want automatic/claude", wire.ActionMode, wire.RuntimeID)
	}
}
