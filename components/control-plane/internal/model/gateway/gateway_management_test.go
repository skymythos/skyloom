package llmgateway

import (
	"errors"
	"path/filepath"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestGatewayDisablePreservesSelectionsAndCredentialsAcrossReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateways.json")
	registry, err := New(Config{Path: path, EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	gateway, err := registry.Save(admin, SaveRequest{Gateway: testGateway()})
	if err != nil || !gatewayEnabled(gateway) {
		t.Fatalf("default enabled gateway: %+v, %v", gateway, err)
	}
	if _, err = registry.SetPlatform(admin, SetPlatformCredentialRequest{GatewayID: gateway.ID, APIKey: "secret"}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SelectPlatformAgentModel(admin, SelectPlatformAgentModelRequest{GatewayID: gateway.ID, Model: "coding"}); err != nil {
		t.Fatal(err)
	}
	enabled := false
	gateway.Enabled = &enabled
	if _, err = registry.Save(admin, SaveRequest{Gateway: gateway, ExpectedRevision: gateway.Revision}); err != nil {
		t.Fatal(err)
	}
	registry, err = New(Config{Path: path, EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	available, err := registry.ListAvailable(admin)
	if err != nil || len(available) != 0 {
		t.Fatalf("disabled gateway advertised: %+v, %v", available, err)
	}
	if _, err = registry.ResolvePlatformAgentModel(admin); !errors.Is(err, ErrGatewayDisabled) {
		t.Fatalf("disabled gateway resolved: %v", err)
	}
	selection, err := registry.GetPlatformAgentModel(admin)
	if err != nil || selection.GatewayID != gateway.ID || selection.Model != "coding" {
		t.Fatalf("disabled gateway lost selected reference: %+v, %v", selection, err)
	}
	credentials, err := registry.StatusPlatform(admin, gateway.ID)
	if err != nil || len(credentials) != 1 || !credentials[0].Configured {
		t.Fatalf("disabled gateway lost credential: %+v, %v", credentials, err)
	}
}

func TestGatewayDeleteRequiresEmptyUnreferencedCatalogAndCAS(t *testing.T) {
	registry, err := New(Config{Path: filepath.Join(t.TempDir(), "gateways.json"), EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	gateway := testGateway()
	gateway.Models = map[string]Model{}
	saved, err := registry.Save(admin, SaveRequest{Gateway: gateway})
	if err != nil {
		t.Fatalf("empty gateway rejected: %v", err)
	}
	if err = registry.Delete(t.Context(), DeleteGatewayRequest{GatewayID: saved.ID, ExpectedRevision: saved.Revision}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unauthorized deletion: %v", err)
	}
	if err = registry.Delete(admin, DeleteGatewayRequest{GatewayID: saved.ID, ExpectedRevision: saved.Revision + 1}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale deletion: %v", err)
	}
	if err = registry.Delete(admin, DeleteGatewayRequest{GatewayID: saved.ID, ExpectedRevision: saved.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.GetAdmin(admin, saved.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted gateway remained: %v", err)
	}
}

func TestGatewayDeleteProtectsEachRetainedReference(t *testing.T) {
	for _, reference := range []string{"cli-binding", "platform-model"} {
		t.Run(reference, func(t *testing.T) {
			repository, err := NewFileRepository(filepath.Join(t.TempDir(), "gateways.json"))
			if err != nil {
				t.Fatal(err)
			}
			gateway, err := normalizeGateway(testGateway())
			if err != nil {
				t.Fatal(err)
			}
			gateway.Models = map[string]Model{}
			gateway, err = repository.SaveGateway(t.Context(), gateway, 0)
			if err != nil {
				t.Fatal(err)
			}
			switch reference {
			case "cli-binding":
				repository.developerAgentCLIProfiles["retained"] = DeveloperAgentCLIProfile{GatewayID: gateway.ID, Enabled: true}
			case "platform-model":
				repository.platformAgentModel = &PlatformAgentModelSelection{GatewayID: gateway.ID}
			}
			if err = repository.DeleteGateway(t.Context(), gateway.ID, gateway.Revision); !errors.Is(err, ErrGatewayInUse) {
				t.Fatalf("retained %s deleted: %v", reference, err)
			}
			if _, err = repository.GetGateway(t.Context(), gateway.ID); err != nil {
				t.Fatalf("protected gateway lost: %v", err)
			}
		})
	}
}

func TestGatewayDeleteProtectsModelAndCredentialHistory(t *testing.T) {
	registry, err := New(Config{Path: filepath.Join(t.TempDir(), "gateways.json"), EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", Roles: []identity.Role{identity.RoleSystemAdmin}})
	gateway, err := registry.Save(admin, SaveRequest{Gateway: testGateway()})
	if err != nil {
		t.Fatal(err)
	}
	if err = registry.Delete(admin, DeleteGatewayRequest{GatewayID: gateway.ID, ExpectedRevision: gateway.Revision}); !errors.Is(err, ErrGatewayInUse) {
		t.Fatalf("gateway with models deleted: %v", err)
	}
	if _, err = registry.SetPlatform(admin, SetPlatformCredentialRequest{GatewayID: gateway.ID, APIKey: "preserve-secret"}); err != nil {
		t.Fatal(err)
	}
	gateway.Models = map[string]Model{}
	gateway, err = registry.Save(admin, SaveRequest{Gateway: gateway, ExpectedRevision: gateway.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if err = registry.Delete(admin, DeleteGatewayRequest{GatewayID: gateway.ID, ExpectedRevision: gateway.Revision}); err != nil {
		t.Fatalf("credential history prevented archival: %v", err)
	}
	repository := registry.repository.(*FileRepository)
	latest, err := repository.GetPlatformCredential(admin, gateway.ID, 0)
	if err != nil || latest.Configured || latest.Revision != 2 {
		t.Fatalf("active credential not revoked: %+v, %v", latest, err)
	}
	historical := repository.platformCredentials[gateway.ID][0]
	if !historical.Configured || historical.Ciphertext == "" {
		t.Fatalf("credential history lost: %+v", historical)
	}
	reloaded, err := New(Config{Path: repository.path, EncryptionKey: testKey()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = reloaded.GetAdmin(admin, gateway.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("archived gateway restored: %v", err)
	}
	if _, err = reloaded.ResolvePlatformModel(admin, ModelRef{GatewayID: gateway.ID, Model: "coding"}, 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("archived gateway resolved: %v", err)
	}
}
