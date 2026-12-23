package enterpriseconnector_test

import (
	"errors"
	"testing"
	"time"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	enterpriseconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/enterpriseconnectortest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func assertRetiredAccountProviderIgnored(t *testing.T, repository enterpriseconnector.Repository) {
	t.Helper()
	legacy := enterpriseconnector.ProviderConfig{OrganizationID: enterpriseconnector.DefaultOrganizationID, ID: "apigo", Name: "ApiGo", Region: enterpriseconnector.ProviderRegionGlobal, AppID: "retired-client", PublicBaseURL: "https://fusion.example", LoginEnabled: true, UpdatedBy: "legacy", UpdatedAt: time.Now().UTC()}
	secret := enterpriseconnector.TokenEnvelope{Ciphertext: "unreadable-legacy-secret", KeyVersion: "retired-version"}
	if _, err := repository.SaveProviderConfig(t.Context(), enterpriseconnector.ProviderConfigRecord{Config: legacy}, &secret, 0); err != nil {
		t.Fatal(err)
	}
	service, err := enterpriseconnector.Open(t.Context(), enterpriseconnector.Config{Repository: repository, Cipher: testCipher{}, Issuer: fakeIssuer{}, Importer: &fakeImporter{}, TenantVerifier: fakeTenantVerifier{}})
	if err != nil {
		t.Fatalf("retired configuration prevented startup: %v", err)
	}
	admin := enterpriseconnector.Principal{SubjectID: "admin", SystemAdmin: true}
	items, err := service.ListProviderConfigs(t.Context(), admin, enterpriseconnector.DefaultOrganizationID)
	if err != nil || len(items) != 0 {
		t.Fatalf("retired provider exposed in configuration: %#v %v", items, err)
	}
	for _, status := range service.ListProviderStatuses(t.Context(), enterpriseconnector.DefaultOrganizationID) {
		if status.ID == "apigo" {
			t.Fatal("retired provider exposed in login methods")
		}
	}
	if _, err := service.BeginLogin(t.Context(), enterpriseconnector.BeginLoginRequest{Provider: legacy.ID}); !errors.Is(err, enterpriseconnector.ErrProviderUnavailable) {
		t.Fatalf("retired login error: %v", err)
	}
	if _, err := service.SaveProviderConfig(t.Context(), admin, enterpriseconnector.SaveProviderConfigRequest{Config: legacy}); !errors.Is(err, enterpriseconnector.ErrInvalid) {
		t.Fatalf("retired provider remained writable: %v", err)
	}
	if _, _, err := service.BootstrapProviderConfig(t.Context(), enterpriseconnector.BootstrapProviderConfigRequest{Config: legacy}); !errors.Is(err, enterpriseconnector.ErrInvalid) {
		t.Fatalf("retired provider remained bootstrappable: %v", err)
	}
	if stored, err := repository.GetProviderConfig(t.Context(), enterpriseconnector.DefaultOrganizationID, legacy.ID); err != nil || stored.Secret != secret {
		t.Fatalf("legacy data changed: %#v %v", stored, err)
	}
}

func TestRetiredAccountProviderDoesNotLoadOrExposeLegacyConfiguration(t *testing.T) {
	assertRetiredAccountProviderIgnored(t, enterpriseconnectortest.NewMemoryRepository())
}

func TestRetiredAccountProviderPostgresPreservesDataAndOtherProviders(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, err := enterpriseconnector.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	assertRetiredAccountProviderIgnored(t, repository)
	service, err := enterpriseconnector.Open(t.Context(), enterpriseconnector.Config{Repository: repository, Cipher: testCipher{}, Issuer: fakeIssuer{}, Importer: &fakeImporter{}, TenantVerifier: fakeTenantVerifier{}})
	if err != nil {
		t.Fatal(err)
	}
	admin := enterpriseconnector.Principal{SubjectID: "admin", SystemAdmin: true}
	config := enterpriseconnector.ProviderConfig{ID: "lark", Name: "Lark", Region: enterpriseconnector.ProviderRegionLark, AppID: "app-a", PublicBaseURL: "https://fusion.example", LoginEnabled: true}
	if _, err := service.SaveProviderConfig(t.Context(), admin, enterpriseconnector.SaveProviderConfigRequest{Config: config, AppSecret: new("secret")}); err != nil {
		t.Fatal(err)
	}
	items, err := service.ListProviderConfigs(t.Context(), admin, enterpriseconnector.DefaultOrganizationID)
	if err != nil || len(items) != 1 || items[0].ID != "lark" || !items[0].SecretConfigured {
		t.Fatalf("active provider unavailable: %#v %v", items, err)
	}
}
