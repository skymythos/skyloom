package llmgateway

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5/pgconn"
	"testing"
	"time"
)

func TestEmbeddingPostgresUpgradePreservesCustomAndReplaysWithTwoSources(t *testing.T) {
	registry := embeddingTestRegistry(t, "postgres")
	repository := registry.repository.(*PostgresRepository)
	ctx := embeddingAdmin(t)
	saved, err := registry.SaveEmbedding(ctx, SaveRequest{Gateway: embeddingGatewayAt("https://old-custom.test")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetEmbeddingPlatform(ctx, SetPlatformCredentialRequest{GatewayID: saved.ID, APIKey: "old-bearer"}); err != nil {
		t.Fatal(err)
	}
	before, err := repository.GetPlatformCredential(ctx, saved.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	// 退回 011 的字段与索引形态，验证真实升级而非只测空库。
	_, err = repository.pool.Exec(ctx, `DROP INDEX IF EXISTS llm_gateways_source_singleton_unique;
 DROP INDEX IF EXISTS llm_gateways_embedding_source_unique;
 ALTER TABLE llm_gateways DROP COLUMN enabled;
 ALTER TABLE llm_gateways DROP COLUMN source;
 CREATE UNIQUE INDEX llm_gateways_kind_singleton_unique ON llm_gateways(kind,singleton);
 ALTER TABLE platform_llm_credential_revisions DROP COLUMN auth_mode,DROP COLUMN header_key;`)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	upgraded, err := repository.GetGateway(ctx, saved.ID)
	if err != nil || upgraded.Source != GatewaySourceCustom || upgraded.Revision != saved.Revision {
		t.Fatal("upgrade changed existing gateway")
	}
	after, err := repository.GetPlatformCredential(ctx, saved.ID, 0)
	if err != nil || after.Ciphertext != before.Ciphertext || credentialAuthMode(after) != "bearer" {
		t.Fatal("upgrade changed old credential")
	}
	if _, err = registry.BootstrapBuiltinEmbedding(ctx, BuiltinEmbeddingConfig{BaseURL: "https://builtin.test", APIKey: "deployment-key"}); err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(ctx); err != nil {
		t.Fatalf("two-source replay failed: %v", err)
	}
	second := embeddingGatewayAt("https://second.test")
	second.ID = "second-custom"
	if _, err = repository.SaveGateway(ctx, second, 0); !errors.Is(err, ErrGatewayAlreadyConfigured) {
		t.Fatalf("duplicate custom allowed: %v", err)
	}
	resolved, err := registry.ResolvePlatformEmbeddingAt(ctx, ModelRef{GatewayID: saved.ID, Model: "vendor/embed"}, 1)
	if err != nil || resolved.AuthHeaderValue != "Bearer old-bearer" {
		t.Fatal("old bearer no longer resolves")
	}
}

func TestEmbeddingBootstrapPreservesRetiredOccupiedID(t *testing.T) {
	registry := embeddingTestRegistry(t, "postgres")
	repository := registry.repository.(*PostgresRepository)
	ctx := embeddingAdmin(t)
	if _, err := repository.pool.Exec(ctx, `INSERT INTO llm_gateways(id,kind,name,base_url,protocols,models,revision,singleton) VALUES('builtin-embedding','embedding','Retired','https://retired.test','[]'::jsonb,'{"vendor/embed":{"providerId":"vendor","modelId":"vendor/embed","embeddingDimension":3}}'::jsonb,5,false)`); err != nil {
		t.Fatal(err)
	}
	created, err := registry.BootstrapBuiltinEmbedding(ctx, BuiltinEmbeddingConfig{BaseURL: "https://builtin.test", APIKey: "builtin-secret"})
	if err != nil || !created {
		t.Fatalf("occupied retired ID bootstrap: %v", err)
	}
	options, err := registry.EmbeddingOptions(ctx)
	if err != nil || !options.Builtin.Available || options.Builtin.GatewayID == builtinEmbeddingGatewayID {
		t.Fatal("retired ID was reused")
	}
	var revision uint64
	if err = repository.pool.QueryRow(ctx, "SELECT revision FROM llm_gateways WHERE id=$1", builtinEmbeddingGatewayID).Scan(&revision); err != nil || revision != 5 {
		t.Fatal("retired gateway was overwritten")
	}
}

func TestEmbeddingAtomicReuseLocksAgainstLegacyMutations(t *testing.T) {
	registry := embeddingTestRegistry(t, "postgres")
	repository := registry.repository.(*PostgresRepository)
	ctx := embeddingAdmin(t)
	gateway, err := registry.SaveEmbedding(ctx, SaveRequest{Gateway: embeddingGatewayAt("https://custom.test")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetEmbeddingPlatform(ctx, SetPlatformCredentialRequest{GatewayID: gateway.ID, APIKey: "legacy-key"}); err != nil {
		t.Fatal(err)
	}
	tx, err := repository.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	scoped := &PostgresRepository{query: tx}
	if _, err = saveEmbeddingGatewayInTransaction(ctx, scoped, gateway, gateway.Revision, true); err != nil {
		t.Fatal(err)
	}
	if _, err = saveEmbeddingCredentialInTransaction(ctx, tx, scoped, gateway.ID, nil, 1); err != nil {
		t.Fatal(err)
	}
	legacy, err := repository.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = legacy.Rollback(ctx) }()
	if _, err = legacy.Exec(ctx, "SET LOCAL lock_timeout='100ms'"); err != nil {
		t.Fatal(err)
	}
	changed := gateway
	changed.Name = "Legacy update"
	_, err = (&PostgresRepository{query: legacy}).SaveGateway(ctx, changed, gateway.Revision)
	var databaseError *pgconn.PgError
	if !errors.As(err, &databaseError) || databaseError.Code != "55P03" {
		t.Fatalf("legacy Gateway write escaped row lock: %v", err)
	}
	cancelCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err = repository.DeletePlatformCredential(cancelCtx, gateway.ID, 1, time.Now()); err == nil {
		t.Fatal("legacy revocation escaped credential pointer lock")
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.SaveGateway(ctx, changed, gateway.Revision); err != nil {
		t.Fatalf("legacy Gateway after rollback: %v", err)
	}
	if _, err = repository.DeletePlatformCredential(ctx, gateway.ID, 1, time.Now()); err != nil {
		t.Fatalf("legacy revocation after rollback: %v", err)
	}
}
