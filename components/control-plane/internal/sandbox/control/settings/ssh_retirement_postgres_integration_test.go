package sandboxsettings

import (
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresMigrationRemovesNativeSSHConfiguration(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	repository := NewPostgresRepository(pool)
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	value := DefaultCatalog("registry.example/workflow:v1", "registry.example/development:v1")
	want := append([]ManagedServiceDefinition(nil), value.Development.ManagedServices...)
	value.Development.ManagedServices = append(value.Development.ManagedServices, ManagedServiceDefinition{ID: "ssh", DisplayName: "SSH", Port: 2222, Protocol: "ssh", Exposure: "node", HealthProbe: "ssh", UserVisible: true})
	value.UpdatedBy, value.UpdatedAt = "test", time.Now().UTC()
	if _, err := repository.Save(t.Context(), value, 0); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := repository.Migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	got, err := repository.Get(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Development.ManagedServices, want) || got.Revision != 2 || got.UpdatedBy != "migration:remove-native-ssh" {
		t.Fatalf("migrated catalog = %#v", got)
	}
	service, err := New(t.Context(), repository, DefaultCatalog("registry.example/workflow:v1", "registry.example/development:v1"))
	if err != nil {
		t.Fatal(err)
	}
	if err := service.Ready(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := repository.Save(t.Context(), got, got.Revision); err != nil {
		t.Fatalf("normal catalog save after migration: %v", err)
	}
}
