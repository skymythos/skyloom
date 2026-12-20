package llmgateway

import (
	"errors"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresMultipleLLMGatewayMigrationReplaysAndRestoresHiddenRowsDisabled(t *testing.T) {
	pool, _, err := identity.OpenPostgres(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository := NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	first, err := normalizeGateway(testGateway())
	if err != nil {
		t.Fatal(err)
	}
	first, err = repository.SaveGateway(t.Context(), first, 0)
	if err != nil {
		t.Fatal(err)
	}
	second := cloneGateway(first)
	second.ID = "second-gateway"
	if _, err = repository.SaveGateway(t.Context(), second, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), "UPDATE llm_gateways SET singleton=NULL WHERE id=$1", first.ID); err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatalf("replay migration with several gateways failed: %v", err)
	}
	values, err := repository.ListGateways(t.Context())
	if err != nil || len(values) != 2 {
		t.Fatalf("hidden historical row lost: %+v, %v", values, err)
	}
	retained, err := repository.GetGateway(t.Context(), first.ID)
	if err != nil || gatewayEnabled(retained) || retained.Revision != first.Revision || retained.Models["coding"].ModelID != first.Models["coding"].ModelID {
		t.Fatalf("historical row activated or rewritten: %+v, %v", retained, err)
	}
}

func TestPostgresEmptyGatewayDeleteProtectsCredentialRows(t *testing.T) {
	pool, _, err := identity.OpenPostgres(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository := NewPostgresRepository(pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	gateway, _ := normalizeGateway(testGateway())
	gateway.Models = map[string]Model{}
	gateway, err = repository.SaveGateway(t.Context(), gateway, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.DeleteGateway(t.Context(), gateway.ID, gateway.Revision+1); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale delete: %v", err)
	}
	if _, err = pool.Exec(t.Context(), "INSERT INTO platform_llm_credentials(gateway_id,configured,revision,updated_at) VALUES($1,false,1,now())", gateway.ID); err != nil {
		t.Fatal(err)
	}
	if err = repository.DeleteGateway(t.Context(), gateway.ID, gateway.Revision); err != nil {
		t.Fatalf("revoked credential history prevented archival: %v", err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.GetGateway(t.Context(), gateway.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("migration restored tombstone: %v", err)
	}
	var retained bool
	if err = pool.QueryRow(t.Context(), "SELECT deleted_at IS NOT NULL FROM llm_gateways WHERE id=$1", gateway.ID).Scan(&retained); err != nil || !retained {
		t.Fatalf("gateway history lost: %v", err)
	}
	if err = pool.QueryRow(t.Context(), "SELECT NOT configured FROM platform_llm_credentials WHERE gateway_id=$1", gateway.ID).Scan(&retained); err != nil || !retained {
		t.Fatalf("credential tombstone lost: %v", err)
	}
	second := cloneGateway(gateway)
	second.ID = "empty-gateway"
	second, err = repository.SaveGateway(t.Context(), second, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.DeleteGateway(t.Context(), second.ID, second.Revision); err != nil {
		t.Fatalf("unreferenced empty gateway could not be deleted: %v", err)
	}
}
