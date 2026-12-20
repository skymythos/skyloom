package llmgateway

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type developerCLIRepository struct {
	Repository
	profiles     []DeveloperAgentCLIProfile
	gateways     []Gateway
	selection    PlatformAgentModelSelection
	profileErr   error
	gatewayErr   error
	selectionErr error
}

func (r developerCLIRepository) ListDeveloperAgentCLIProfiles(context.Context) ([]DeveloperAgentCLIProfile, error) {
	return r.profiles, r.profileErr
}

func (r developerCLIRepository) ListGateways(context.Context) ([]Gateway, error) {
	return r.gateways, r.gatewayErr
}

func (r developerCLIRepository) GetPlatformAgentModel(context.Context) (PlatformAgentModelSelection, error) {
	return r.selection, r.selectionErr
}

func cliTestModel(protocol runnerv1.ModelProtocol, capacity bool) Model {
	model := Model{ProviderID: "gateway", ModelID: "model", Protocol: protocol}
	if capacity {
		model.ContextWindowTokens, model.MaxOutputTokens = 128000, 8192
	}
	return model
}

func cliTestGateway(t *testing.T, id string, models map[string]Model) Gateway {
	t.Helper()
	gateway, err := normalizeGateway(Gateway{ID: id, Name: "LLM Gateway", BaseURL: "https://gateway.example/v1", Models: models})
	if err != nil {
		t.Fatal(err)
	}
	return gateway
}

func cliTestRegistry(t *testing.T, repository Repository) *Registry {
	t.Helper()
	keys, err := NewAESKeyProvider("test", testKey())
	if err != nil {
		t.Fatal(err)
	}
	return NewService(repository, keys)
}

func cliProfile(t *testing.T, profiles []DeveloperAgentCLIProfile, id string) DeveloperAgentCLIProfile {
	t.Helper()
	for _, profile := range profiles {
		if profile.CLIID == id {
			return profile
		}
	}
	t.Fatalf("CLI %q missing from %#v", id, profiles)
	return DeveloperAgentCLIProfile{}
}

func TestDeveloperCLIAutomaticSelectionUsesProtocolCapacityAndStableOrder(t *testing.T) {
	gateways := []Gateway{
		cliTestGateway(t, "z-gateway", map[string]Model{"first": cliTestModel(runnerv1.ModelProtocolOpenAIResponses, true)}),
		cliTestGateway(t, "a-gateway", map[string]Model{
			"responses": cliTestModel(runnerv1.ModelProtocolOpenAIResponses, false),
			"messages":  cliTestModel(runnerv1.ModelProtocolAnthropicMessages, true),
		}),
	}
	for _, test := range []struct {
		name      string
		selection PlatformAgentModelSelection
		wantCodex ModelRef
		wantPi    ModelRef
	}{
		{name: "stable order", wantCodex: ModelRef{"a-gateway", "responses"}, wantPi: ModelRef{"a-gateway", "messages"}},
		{name: "compatible preferred", selection: PlatformAgentModelSelection{GatewayID: "z-gateway", Model: "first"}, wantCodex: ModelRef{"z-gateway", "first"}, wantPi: ModelRef{"z-gateway", "first"}},
		{name: "incompatible preferred", selection: PlatformAgentModelSelection{GatewayID: "a-gateway", Model: "messages"}, wantCodex: ModelRef{"a-gateway", "responses"}, wantPi: ModelRef{"a-gateway", "messages"}},
		{name: "removed preferred", selection: PlatformAgentModelSelection{GatewayID: "removed", Model: "gone"}, wantCodex: ModelRef{"a-gateway", "responses"}, wantPi: ModelRef{"a-gateway", "messages"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			registry := cliTestRegistry(t, developerCLIRepository{gateways: gateways, selection: test.selection})
			profiles, err := registry.ConfiguredDeveloperAgentCLIProfiles(t.Context())
			if err != nil || len(profiles) != 3 {
				t.Fatalf("profiles = %#v, %v", profiles, err)
			}
			for id, want := range map[string]ModelRef{"codex": test.wantCodex, "pi": test.wantPi, "deepseek": test.wantPi} {
				profile := cliProfile(t, profiles, id)
				if profile.RequiresTokenCapacities != agentruntime.RequiresTokenCapacities(id) {
					t.Fatalf("%s capacity requirement differs from runtime definition", id)
				}
				if !profile.Enabled || profile.Revision != 0 || profile.Status != "available" || profile.GatewayID != want.GatewayID || profile.Model != want.Model {
					t.Fatalf("%s profile = %#v, want %#v", id, profile, want)
				}
			}
		})
	}
}

func TestDeveloperCLIAutomaticSelectionUsesNonDefaultAdvertisedProtocol(t *testing.T) {
	model := cliTestModel(runnerv1.ModelProtocolAnthropicMessages, true)
	model.SupportedProtocols = []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIResponses}
	registry := cliTestRegistry(t, developerCLIRepository{gateways: []Gateway{cliTestGateway(t, "gateway", map[string]Model{"dual": model})}})
	profiles, err := registry.ConfiguredDeveloperAgentCLIProfiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, profile := range profiles {
		if profile.Status != "available" || profile.Model != "dual" {
			t.Fatalf("profile = %#v", profile)
		}
	}
}

func TestDeveloperCLIStoredDisabledAndUnavailableBindingsRemainAuthoritative(t *testing.T) {
	t.Setenv(agentruntime.OptionalRuntimesEnv, "claude")
	registry := cliTestRegistry(t, developerCLIRepository{
		profiles: []DeveloperAgentCLIProfile{
			{CLIID: "codex", Enabled: false, GatewayID: "removed", Model: "old", Revision: 2},
			{CLIID: "claude", Enabled: true, GatewayID: "gateway", Model: "responses", Revision: 3},
			{CLIID: "pi", Enabled: true, GatewayID: "gateway", Model: "missing", Revision: 4},
		},
		gateways: []Gateway{cliTestGateway(t, "gateway", map[string]Model{
			"responses": cliTestModel(runnerv1.ModelProtocolOpenAIResponses, true),
			"messages":  cliTestModel(runnerv1.ModelProtocolAnthropicMessages, true),
		})},
	})
	profiles, err := registry.ConfiguredDeveloperAgentCLIProfiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]struct {
		model    string
		status   string
		code     string
		revision uint64
	}{
		"codex":  {"old", "disabled", "", 2},
		"claude": {"responses", "unavailable", "protocol_unsupported", 3},
		"pi":     {"missing", "unavailable", "model_unavailable", 4},
	} {
		profile := cliProfile(t, profiles, id)
		if profile.Model != want.model || profile.Status != want.status || profile.StatusCode != want.code || profile.Revision != want.revision {
			t.Fatalf("%s changed explicit binding: %#v", id, profile)
		}
	}
}

func TestDeveloperCLIExistingCompatibleBindingIsNotReplacedByPreferredModel(t *testing.T) {
	registry := cliTestRegistry(t, developerCLIRepository{
		profiles:  []DeveloperAgentCLIProfile{{CLIID: "codex", Enabled: true, GatewayID: "gateway", Model: "bound", Revision: 1}},
		selection: PlatformAgentModelSelection{GatewayID: "gateway", Model: "default"},
		gateways: []Gateway{cliTestGateway(t, "gateway", map[string]Model{
			"bound": cliTestModel(runnerv1.ModelProtocolOpenAIResponses, true), "default": cliTestModel(runnerv1.ModelProtocolOpenAIResponses, true),
		})},
	})
	profiles, err := registry.ConfiguredDeveloperAgentCLIProfiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if profile := cliProfile(t, profiles, "codex"); profile.Model != "bound" || profile.Revision != 1 || profile.Status != "available" {
		t.Fatalf("explicit profile changed: %#v", profile)
	}
}

func TestDeveloperCLINoCompatibleCandidateStaysUnavailableUntilCatalogChanges(t *testing.T) {
	registry := cliTestRegistry(t, developerCLIRepository{selectionErr: ErrNotFound})
	profiles, err := registry.ConfiguredDeveloperAgentCLIProfiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, profile := range profiles {
		if !profile.Enabled || profile.Revision != 0 || profile.GatewayID != "" || profile.StatusCode != "model_unavailable" {
			t.Fatalf("empty catalog profile = %#v", profile)
		}
	}
	registry.repository = developerCLIRepository{gateways: []Gateway{cliTestGateway(t, "gateway", map[string]Model{"model": cliTestModel(runnerv1.ModelProtocolOpenAIResponses, false)})}}
	profiles, err = registry.ConfiguredDeveloperAgentCLIProfiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if profile := cliProfile(t, profiles, "codex"); profile.Status != "available" {
		t.Fatalf("new compatible model did not appear: %#v", profile)
	}
	for _, id := range []string{"deepseek", "pi"} {
		if profile := cliProfile(t, profiles, id); profile.StatusCode != "model_unavailable" {
			t.Fatalf("unsupported CLI = %#v", profile)
		}
	}
}

func TestDeveloperCLIExistingPiWithoutCapacityReportsCapabilityMissing(t *testing.T) {
	registry := cliTestRegistry(t, developerCLIRepository{
		profiles: []DeveloperAgentCLIProfile{{CLIID: "pi", Enabled: true, GatewayID: "gateway", Model: "model", Revision: 1}},
		gateways: []Gateway{cliTestGateway(t, "gateway", map[string]Model{"model": cliTestModel(runnerv1.ModelProtocolOpenAIResponses, false)})},
	})
	profiles, err := registry.ConfiguredDeveloperAgentCLIProfiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if profile := cliProfile(t, profiles, "pi"); profile.StatusCode != "model_capabilities_missing" || profile.Model != "model" {
		t.Fatalf("Pi profile = %#v", profile)
	}
}

func TestDeveloperCLIRepositoryAndInvalidCatalogErrorsAreNotHidden(t *testing.T) {
	failure := errors.New("repository unavailable")
	for _, repository := range []developerCLIRepository{
		{profileErr: failure}, {gatewayErr: failure}, {selectionErr: failure},
	} {
		registry := cliTestRegistry(t, repository)
		if _, err := registry.ConfiguredDeveloperAgentCLIProfiles(t.Context()); !errors.Is(err, failure) {
			t.Fatalf("error = %v, want repository failure", err)
		}
	}
	gateway := cliTestGateway(t, "gateway", map[string]Model{"model": cliTestModel(runnerv1.ModelProtocolOpenAIResponses, true)})
	model := gateway.Models["model"]
	model.Protocol = "unknown"
	gateway.Models["model"] = model
	registry := cliTestRegistry(t, developerCLIRepository{gateways: []Gateway{gateway}})
	if _, err := registry.ConfiguredDeveloperAgentCLIProfiles(t.Context()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid model error = %v", err)
	}
}

func TestDeveloperCLIAdminAndExecutionViewsShareAutomaticDefaultsWithoutPersistence(t *testing.T) {
	repository, err := NewFileRepository(filepath.Join(t.TempDir(), "gateway.json"))
	if err != nil {
		t.Fatal(err)
	}
	registry := cliTestRegistry(t, repository)
	admin := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}})
	if _, err := registry.Save(admin, SaveRequest{Gateway: cliTestGateway(t, "gateway", map[string]Model{"model": cliTestModel(runnerv1.ModelProtocolOpenAIResponses, true)})}); err != nil {
		t.Fatal(err)
	}
	adminProfiles, err := registry.ListDeveloperAgentCLIProfiles(admin)
	if err != nil {
		t.Fatal(err)
	}
	executionProfiles, err := registry.ConfiguredDeveloperAgentCLIProfiles(t.Context())
	if err != nil || !reflect.DeepEqual(adminProfiles, executionProfiles) {
		t.Fatalf("effective views differ: %#v, %#v, %v", adminProfiles, executionProfiles, err)
	}
	stored, err := repository.ListDeveloperAgentCLIProfiles(t.Context())
	if err != nil || len(stored) != 0 {
		t.Fatalf("automatic profiles were persisted: %#v, %v", stored, err)
	}
	member := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "member", Roles: []iam.Role{iam.RoleWorkspaceAdmin}})
	if _, err := registry.ListDeveloperAgentCLIProfiles(member); !errors.Is(err, ErrForbidden) {
		t.Fatalf("member admin list error = %v", err)
	}
}

func TestDeveloperCLICatalogSkipsEmbeddingModels(t *testing.T) {
	embedding := Gateway{ID: "embedding", Kind: GatewayKindEmbedding, Models: map[string]Model{"vector": {ProviderID: "gateway", ModelID: "vector", EmbeddingDimension: 1024}}}
	registry := cliTestRegistry(t, developerCLIRepository{gateways: []Gateway{embedding}})
	profiles, err := registry.ConfiguredDeveloperAgentCLIProfiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, profile := range profiles {
		if profile.Model != "" {
			t.Fatalf("embedding model selected: %#v", profile)
		}
	}
}

func TestDeveloperCLIAutomaticDefaultsCanBeDisabledWithoutBindingAndReloaded(t *testing.T) {
	for _, hasCandidate := range []bool{true, false} {
		t.Run(map[bool]string{true: "compatible model", false: "empty catalog"}[hasCandidate], func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "gateway.json")
			repository, err := NewFileRepository(path)
			if err != nil {
				t.Fatal(err)
			}
			registry := cliTestRegistry(t, repository)
			admin := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}})
			gateway := cliTestGateway(t, "gateway", map[string]Model{"model": cliTestModel(runnerv1.ModelProtocolOpenAIResponses, true)})
			if hasCandidate {
				if _, err := registry.Save(admin, SaveRequest{Gateway: gateway}); err != nil {
					t.Fatal(err)
				}
			}
			profiles, err := registry.ListDeveloperAgentCLIProfiles(admin)
			if err != nil || !cliProfile(t, profiles, "codex").Enabled || cliProfile(t, profiles, "codex").Revision != 0 {
				t.Fatalf("automatic profile = %#v, %v", profiles, err)
			}
			disabled, err := registry.ConfigureDeveloperAgentCLIProfile(admin, ConfigureDeveloperAgentCLIProfileRequest{CLIID: "codex", Enabled: false})
			if err != nil || disabled.Enabled || disabled.Status != "disabled" || disabled.Revision != 1 || disabled.GatewayID != "" || disabled.Model != "" {
				t.Fatalf("disable automatic profile = %#v, %v", disabled, err)
			}
			reloaded, err := NewFileRepository(path)
			if err != nil {
				t.Fatalf("reload disabled tombstone: %v", err)
			}
			registry = cliTestRegistry(t, reloaded)
			if !hasCandidate {
				if _, err := registry.Save(admin, SaveRequest{Gateway: gateway}); err != nil {
					t.Fatal(err)
				}
			}
			profiles, err = registry.ListDeveloperAgentCLIProfiles(admin)
			if err != nil || cliProfile(t, profiles, "codex").Enabled || cliProfile(t, profiles, "codex").Status != "disabled" {
				t.Fatalf("disabled profile changed after reload/catalog addition: %#v, %v", profiles, err)
			}
			if _, err := registry.ConfigureDeveloperAgentCLIProfile(admin, ConfigureDeveloperAgentCLIProfileRequest{CLIID: "codex", Enabled: false}); !errors.Is(err, ErrRevisionConflict) {
				t.Fatalf("stale disable error = %v", err)
			}
			if _, err := registry.ConfigureDeveloperAgentCLIProfile(admin, ConfigureDeveloperAgentCLIProfileRequest{CLIID: "codex", Enabled: true, ExpectedRevision: 1}); !errors.Is(err, ErrInvalid) {
				t.Fatalf("enable without binding error = %v", err)
			}
		})
	}
}

func TestDeveloperCLIRejectsIncompleteBindingAndEnabledTombstone(t *testing.T) {
	for _, profile := range []DeveloperAgentCLIProfile{
		{CLIID: "codex", Enabled: true},
		{CLIID: "codex", GatewayID: "gateway"},
		{CLIID: "codex", Model: "model"},
	} {
		repository, err := NewFileRepository(filepath.Join(t.TempDir(), "gateway.json"))
		if err != nil {
			t.Fatal(err)
		}
		registry := cliTestRegistry(t, repository)
		admin := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}})
		request := ConfigureDeveloperAgentCLIProfileRequest{CLIID: profile.CLIID, Enabled: profile.Enabled, GatewayID: profile.GatewayID, Model: profile.Model}
		if _, err := registry.ConfigureDeveloperAgentCLIProfile(admin, request); !errors.Is(err, ErrInvalid) {
			t.Fatalf("incomplete request %#v error = %v", request, err)
		}
		profile.Revision, profile.UpdatedBy = 1, "admin"
		if _, err := repository.SaveDeveloperAgentCLIProfile(t.Context(), profile, 0); err != nil {
			t.Fatal(err)
		}
		if _, err := NewFileRepository(repository.path); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid file binding %#v reload error = %v", profile, err)
		}
	}
}
