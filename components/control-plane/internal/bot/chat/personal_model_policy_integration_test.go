package workspaceagent_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func credentialBoundaryModels(t *testing.T) (*llmgateway.Registry, *workspaceagent.PlatformModelResolver, context.Context, context.Context) {
	t.Helper()
	gateway, err := llmgateway.New(llmgateway.Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: []byte("0123456789abcdef0123456789abcdef")})
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	user := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a"})
	if _, err = gateway.Save(admin, llmgateway.SaveRequest{Gateway: llmgateway.Gateway{ID: "models", Name: "Models", BaseURL: "https://models.invalid/v1", Models: map[string]llmgateway.Model{"coding": {ProviderID: "openai", ModelID: "coding-model", Protocol: runnerv1.ModelProtocolOpenAIResponses}}}}); err != nil {
		t.Fatal(err)
	}
	if _, err = gateway.SetPlatform(admin, llmgateway.SetPlatformCredentialRequest{GatewayID: "models", APIKey: "platform-only"}); err != nil {
		t.Fatal(err)
	}
	if _, err = gateway.SelectPlatformAgentModel(admin, llmgateway.SelectPlatformAgentModelRequest{GatewayID: "models", Model: "coding"}); err != nil {
		t.Fatal(err)
	}
	models, err := workspaceagent.NewPlatformModelResolver(gateway)
	if err != nil {
		t.Fatal(err)
	}
	return gateway, models, admin, user
}

// 同一模型目录拥有平台 Key 时，员工没有个人 Key 仍被拒绝；平台助手继续可用。
func TestPersonalExecutionCannotUsePlatformCredential(t *testing.T) {
	_, models, _, user := credentialBoundaryModels(t)
	if _, err := models.Personal().Lock(user); !errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
		t.Fatalf("personal execution admitted with platform key: %v", err)
	}
	lock, err := models.Lock(user)
	if err != nil {
		t.Fatal(err)
	}
	platform, err := models.Resolve(user, lock)
	if err != nil || platform.APIKey != "platform-only" {
		t.Fatalf("platform assistant stopped working: %v", err)
	}
	if _, err = models.Personal().Resolve(user, lock); !errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
		t.Fatalf("legacy platform snapshot entered personal execution: %v", err)
	}
	available, err := models.ListAvailableModels(user, workspaceagent.ConversationTypeAgentSession, "codex")
	if err != nil || len(available.Models) != 1 {
		t.Fatalf("catalog must remain visible for configuration: %+v, %v", available, err)
	}
}

type platformOnlyModels struct {
	workspaceagent.PlatformAgentModelResolver
}

func TestPersonalModelPolicyRejectsInvalidScopeAndCatalog(t *testing.T) {
	_, models, _, user := credentialBoundaryModels(t)
	if models.ForConversation(workspaceagent.ConversationTypeAssistantChat) != models {
		t.Fatal("platform assistant lost its model scope")
	}
	personal := models.ForConversation(workspaceagent.ConversationTypeAgentSession)
	if _, err := personal.Lock(user); !errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
		t.Fatalf("personal scope used the platform key: %v", err)
	}
	if _, err := models.LockModel(t.Context(), workspaceagent.ModelRef{GatewayID: "models", Model: "coding"}, "codex"); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("unauthenticated personal selection: %v", err)
	}
	lock := testModelLock
	lock.CredentialUserID, lock.CredentialRevision = "user-a", 0
	if _, err := models.ResolvePersonal(user, lock); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("invalid frozen revision: %v", err)
	}
	for _, runtime := range []string{"", "unsupported"} {
		err := models.ValidateCatalogModel(user, workspaceagent.ModelRef{GatewayID: "models", Model: "coding"}, runtime)
		if runtime == "" && err != nil || runtime != "" && !errors.Is(err, workspaceagent.ErrInvalid) {
			t.Fatalf("catalog runtime %q: %v", runtime, err)
		}
	}
	if err := models.ValidateCatalogModel(user, workspaceagent.ModelRef{GatewayID: "models", Model: "missing"}, ""); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("missing model: %v", err)
	}
	if err := models.ValidateCatalogModel(user, workspaceagent.ModelRef{GatewayID: "missing", Model: "coding"}, ""); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("missing gateway: %v", err)
	}
}

func TestPersonalModelPolicyRequiresConfiguredPersonalSource(t *testing.T) {
	_, models, _, user := credentialBoundaryModels(t)
	platform, _ := workspaceagent.NewPlatformModelResolver(platformOnlyModels{models.ModelsForTest()})
	if _, err := platform.LockPersonal(user, ""); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("unconfigured personal resolver silently fell back: %v", err)
	}
	if _, err := platform.LockModel(user, workspaceagent.ModelRef{GatewayID: "models", Model: "coding"}, ""); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("unconfigured selected resolver silently fell back: %v", err)
	}
	lock := testModelLock
	lock.CredentialUserID = "user-a"
	if _, err := platform.ResolvePersonal(user, lock); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("unconfigured frozen resolver silently fell back: %v", err)
	}
	if err := platform.ValidateCatalogModel(user, workspaceagent.ModelRef{}, ""); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("missing catalog: %v", err)
	}
}

func TestPersonalExecutionWorksWithoutPlatformKey(t *testing.T) {
	gateway, models, admin, user := credentialBoundaryModels(t)
	if _, err := gateway.SetCurrent(user, llmgateway.SetCredentialRequest{GatewayID: "models", APIKey: "user-only"}); err != nil {
		t.Fatal(err)
	}
	if _, err := gateway.DeletePlatform(admin, llmgateway.DeletePlatformCredentialRequest{GatewayID: "models", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	lock, err := models.Personal().Lock(user)
	if err != nil || lock.CredentialUserID != "user-a" {
		t.Fatalf("personal lock = %+v, %v", lock, err)
	}
	resolved, err := models.Personal().Resolve(user, lock)
	if err != nil || resolved.APIKey != "user-only" {
		t.Fatalf("personal key not used: %v", err)
	}
	other := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-b"})
	if _, err = models.Personal().Resolve(other, lock); !errors.Is(err, llmgateway.ErrForbidden) {
		t.Fatalf("another user read the frozen credential: %v", err)
	}
	if err = models.ValidateCatalogModel(user, workspaceagent.ModelRef{GatewayID: "models", Model: "coding"}, "codex"); err != nil {
		t.Fatalf("metadata validation depends on platform key: %v", err)
	}
	if _, err = gateway.ConfigureDeveloperAgentCLIProfile(admin, llmgateway.ConfigureDeveloperAgentCLIProfileRequest{CLIID: "codex", Enabled: true, GatewayID: "models", Model: "coding"}); err != nil {
		t.Fatalf("personal CLI configuration depends on platform key: %v", err)
	}
}

func TestPersonalFrozenCredentialSurvivesRotationAndStopsAfterDeletion(t *testing.T) {
	gateway, models, _, user := credentialBoundaryModels(t)
	if _, err := gateway.SetCurrent(user, llmgateway.SetCredentialRequest{GatewayID: "models", APIKey: "user-first"}); err != nil {
		t.Fatal(err)
	}
	lock, err := models.Personal().Lock(user)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = gateway.SetCurrent(user, llmgateway.SetCredentialRequest{GatewayID: "models", APIKey: "user-second", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	old, err := models.Personal().Resolve(user, lock)
	if err != nil || old.APIKey != "user-first" {
		t.Fatalf("rotation replaced a frozen key: %v", err)
	}
	if _, err = gateway.DeleteCurrent(user, llmgateway.DeleteCredentialRequest{GatewayID: "models", ExpectedRevision: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err = models.Personal().Resolve(user, lock); !errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
		t.Fatalf("deleted authorization inherited another key: %v", err)
	}
}
