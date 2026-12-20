package llmgateway

import (
	"context"
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func cliPostgresRegistry(t *testing.T) (*Registry, *pgxpool.Pool, context.Context) {
	t.Helper()
	pool, _, err := iam.OpenPostgres(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository := NewPostgresRepository(pool)
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	admin := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}})
	return cliTestRegistry(t, repository), pool, admin
}

func TestPostgresDeveloperCLIAutomaticProfileDisableRoundTrip(t *testing.T) {
	for _, hasCandidate := range []bool{true, false} {
		t.Run(map[bool]string{true: "compatible model", false: "empty catalog"}[hasCandidate], func(t *testing.T) {
			registry, pool, ctx := cliPostgresRegistry(t)
			if hasCandidate {
				gateway := cliTestGateway(t, "gateway", map[string]Model{"coding": cliTestModel(runnerv1.ModelProtocolOpenAIResponses, true)})
				if _, err := registry.Save(ctx, SaveRequest{Gateway: gateway}); err != nil {
					t.Fatal(err)
				}
			}
			profiles, err := registry.ListDeveloperAgentCLIProfiles(ctx)
			if err != nil || cliProfile(t, profiles, "codex").Revision != 0 || !cliProfile(t, profiles, "codex").Enabled {
				t.Fatalf("automatic profile = %#v, %v", profiles, err)
			}
			disabled, err := registry.ConfigureDeveloperAgentCLIProfile(ctx, ConfigureDeveloperAgentCLIProfileRequest{CLIID: "codex", Enabled: false})
			if err != nil || disabled.Enabled || disabled.Revision != 1 || disabled.GatewayID != "" || disabled.Model != "" {
				t.Fatalf("disable result = %#v, %v", disabled, err)
			}
			repository := NewPostgresRepository(pool)
			if err := repository.Migrate(ctx); err != nil {
				t.Fatalf("replay migration with tombstone: %v", err)
			}
			profiles, err = cliTestRegistry(t, repository).ListDeveloperAgentCLIProfiles(ctx)
			if err != nil || cliProfile(t, profiles, "codex").Enabled || cliProfile(t, profiles, "codex").Status != "disabled" {
				t.Fatalf("disabled roundtrip = %#v, %v", profiles, err)
			}
			if _, err := registry.ConfigureDeveloperAgentCLIProfile(ctx, ConfigureDeveloperAgentCLIProfileRequest{CLIID: "codex", Enabled: false, ExpectedRevision: 1}); err != nil {
				t.Fatalf("update tombstone: %v", err)
			}
		})
	}
}

func TestPostgresDeveloperCLIDisabledBindingMigrationPreservesLegacyBindingsAndConstraints(t *testing.T) {
	registry, pool, ctx := cliPostgresRegistry(t)
	gateway := cliTestGateway(t, "gateway", map[string]Model{"coding": cliTestModel(runnerv1.ModelProtocolOpenAIResponses, true)})
	if _, err := registry.Save(ctx, SaveRequest{Gateway: gateway}); err != nil {
		t.Fatal(err)
	}
	bound, err := registry.ConfigureDeveloperAgentCLIProfile(ctx, ConfigureDeveloperAgentCLIProfileRequest{CLIID: "codex", Enabled: true, GatewayID: "gateway", Model: "coding"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE platform_developer_agent_cli_profiles DROP CONSTRAINT developer_agent_cli_profile_binding_check; ALTER TABLE platform_developer_agent_cli_profiles ALTER COLUMN gateway_id SET NOT NULL`); err != nil {
		t.Fatal(err)
	}
	repository := NewPostgresRepository(pool)
	for range 2 {
		if err := repository.Migrate(ctx); err != nil {
			t.Fatalf("upgrade/replay legacy binding migration: %v", err)
		}
	}
	profiles, err := registry.ListDeveloperAgentCLIProfiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := cliProfile(t, profiles, "codex"); got.GatewayID != bound.GatewayID || got.Model != bound.Model || got.Revision != bound.Revision || !got.Enabled {
		t.Fatalf("migration changed old binding: %#v", got)
	}
	for _, test := range []struct {
		name      string
		enabled   bool
		gatewayID *string
		model     string
		code      string
	}{
		{name: "enabled unbound", enabled: true, code: "23514"},
		{name: "partial null gateway", model: "coding", code: "23514"},
		{name: "partial empty model", gatewayID: new("gateway"), code: "23514"},
		{name: "missing foreign gateway", gatewayID: new("missing"), model: "coding", code: "23503"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := pool.Exec(ctx, `INSERT INTO platform_developer_agent_cli_profiles(cli_id,enabled,gateway_id,model,revision,updated_by,updated_at) VALUES('invalid', $1,$2,$3,1,'admin',now())`, test.enabled, test.gatewayID, test.model)
			var postgresError *pgconn.PgError
			if !errors.As(err, &postgresError) || postgresError.Code != test.code {
				t.Fatalf("invalid binding code = %v, want %s", err, test.code)
			}
		})
	}
}
