package application

import (
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/webhookconfig"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPublicAddressesImportLegacyDeploymentOnlyBeforeAdminSave(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo := webhookconfig.NewPostgresRepository(pool)
	opener := infraOpener{stores: infra{webhookConfig: repo}}
	t.Setenv("FUSION_PUBLIC_BASE_URL", "https://legacy.example/")
	if err := opener.migratePublicAddresses(t.Context()); err != nil {
		t.Fatal(err)
	}
	config, err := repo.Get(t.Context())
	if err != nil || config.ConsolePublicBaseURL != "https://legacy.example" || config.PublicBaseURL != "" || config.Revision != 1 {
		t.Fatalf("legacy import = %+v %v", config, err)
	}
	if _, err := repo.Save(t.Context(), "https://hooks.example", "", config.Revision); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FUSION_PUBLIC_BASE_URL", "https://outdated.example/invalid-path")
	if err := opener.migratePublicAddresses(t.Context()); err != nil {
		t.Fatal(err)
	}
	config, err = repo.Get(t.Context())
	if err != nil || config.ConsolePublicBaseURL != "" || config.PublicBaseURL != "https://hooks.example" || config.Revision != 2 {
		t.Fatalf("restart overwrote platform values = %+v %v", config, err)
	}
}
