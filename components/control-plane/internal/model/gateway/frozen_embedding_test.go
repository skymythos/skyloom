package llmgateway

import (
	"errors"
	"testing"
)

func TestFrozenPlatformEmbeddingSurvivesCatalogReplacement(t *testing.T) {
	for _, backend := range []string{"file", "postgres"} {
		t.Run(backend, func(t *testing.T) { testFrozenEmbeddingCatalogReplacement(t, embeddingTestRegistry(t, backend)) })
	}
}
func testFrozenEmbeddingCatalogReplacement(t *testing.T, registry *Registry) {
	t.Helper()
	ctx := embeddingAdmin(t)
	gateway, err := registry.SaveEmbedding(ctx, SaveRequest{Gateway: embeddingGatewayAt("https://embedding.test")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetEmbeddingPlatform(ctx, SetPlatformCredentialRequest{GatewayID: gateway.ID, HeaderKey: "X-Key", HeaderValue: "frozen-secret"}); err != nil {
		t.Fatal(err)
	}
	reference := ModelRef{GatewayID: gateway.ID, Model: "vendor/embed"}
	frozen := Model{ModelID: reference.Model, EmbeddingDimension: 3, BaseURL: gateway.BaseURL}
	// 先改变同 ID 的维度，再删除旧 ID；两个变化都不能改写已有索引的冻结合同。
	changed := gateway
	changed.Models = cloneModels(gateway.Models)
	model := changed.Models[reference.Model]
	model.EmbeddingDimension = 9
	changed.Models[reference.Model] = model
	changed, err = registry.SaveEmbedding(ctx, SaveRequest{Gateway: changed, ExpectedRevision: gateway.Revision})
	if err != nil {
		t.Fatal(err)
	}
	assertFrozenEmbedding(t, registry, reference, frozen)
	changed.Models = map[string]Model{"vendor/new": {ProviderID: "vendor", ModelID: "vendor/new", EmbeddingDimension: 5}}
	if _, err = registry.SaveEmbedding(ctx, SaveRequest{Gateway: changed, ExpectedRevision: changed.Revision}); err != nil {
		t.Fatal(err)
	}
	assertFrozenEmbedding(t, registry, reference, frozen)
	if _, err = registry.ResolvePlatformEmbeddingAt(ctx, reference, 1); !errors.Is(err, ErrNotFound) {
		t.Fatal("new creation still accepted removed catalog model")
	}
	if _, err = registry.DeleteEmbeddingPlatform(ctx, DeletePlatformCredentialRequest{GatewayID: gateway.ID, ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.ResolveFrozenPlatformEmbeddingAt(ctx, reference, frozen, 1); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatalf("revoked frozen credential resolved: %v", err)
	}
}
func assertFrozenEmbedding(t *testing.T, registry *Registry, reference ModelRef, frozen Model) {
	t.Helper()
	resolved, err := registry.ResolveFrozenPlatformEmbeddingAt(t.Context(), reference, frozen, 1)
	if err != nil || resolved.Dimension != 3 || resolved.ModelID != reference.Model || resolved.RawBaseURL != frozen.BaseURL || resolved.AuthHeaderValue != "frozen-secret" {
		t.Fatalf("frozen contract changed with mutable catalog: %v", err)
	}
}
func TestFrozenPlatformEmbeddingValidatesTrustedSnapshot(t *testing.T) {
	registry := embeddingTestRegistry(t, "file")
	ctx := embeddingAdmin(t)
	gateway, err := registry.SaveEmbedding(ctx, SaveRequest{Gateway: embeddingGatewayAt("https://embedding.test")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetEmbeddingPlatform(ctx, SetPlatformCredentialRequest{GatewayID: gateway.ID, APIKey: "key"}); err != nil {
		t.Fatal(err)
	}
	reference := ModelRef{GatewayID: gateway.ID, Model: "vendor/embed"}
	invalid := []Model{{ModelID: "different", EmbeddingDimension: 3}, {ModelID: reference.Model}, {ModelID: reference.Model, EmbeddingDimension: -1}}
	for _, frozen := range invalid {
		if _, err = registry.ResolveFrozenPlatformEmbeddingAt(ctx, reference, frozen, 1); !errors.Is(err, ErrInvalid) {
			t.Fatal("invalid frozen model accepted")
		}
	}
	frozen := Model{ModelID: reference.Model, EmbeddingDimension: 3, BaseURL: "https://unknown.test"}
	if _, err = registry.ResolveFrozenPlatformEmbeddingAt(ctx, reference, frozen, 1); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatal("unknown frozen endpoint accepted")
	}
	frozen.BaseURL = "https://embedding.test?invalid=1"
	if _, err = registry.ResolveFrozenPlatformEmbeddingAt(ctx, reference, frozen, 1); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatal("invalid frozen endpoint accepted")
	}
	frozen.BaseURL = ""
	if _, err = registry.ResolveFrozenPlatformEmbeddingAt(ctx, reference, frozen, 0); !errors.Is(err, ErrInvalid) {
		t.Fatal("unversioned frozen credential accepted")
	}
	if _, err = registry.ResolveFrozenPlatformEmbeddingAt(ctx, ModelRef{GatewayID: "missing", Model: reference.Model}, frozen, 1); !errors.Is(err, ErrNotFound) {
		t.Fatal("missing frozen gateway accepted")
	}
	if _, err = registry.ResolveFrozenPlatformEmbeddingAt(ctx, reference, frozen, 1); err != nil {
		t.Fatalf("legacy missing frozen endpoint: %v", err)
	}
}

func TestFrozenEmbeddingUsesOnlyExistingTrustedOverride(t *testing.T) {
	registry := embeddingTestRegistry(t, "file")
	ctx := embeddingAdmin(t)
	gateway := embeddingGatewayAt("https://embedding.test")
	gateway.Models["vendor/new"] = Model{ProviderID: "vendor", ModelID: "vendor/new", EmbeddingDimension: 5, BaseURL: "https://trusted-override.test"}
	gateway, err := registry.SaveEmbedding(ctx, SaveRequest{Gateway: gateway})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetEmbeddingPlatform(ctx, SetPlatformCredentialRequest{GatewayID: gateway.ID, APIKey: "key"}); err != nil {
		t.Fatal(err)
	}
	reference := ModelRef{GatewayID: gateway.ID, Model: "historical/model"}
	frozen := Model{ModelID: reference.Model, EmbeddingDimension: 3, BaseURL: "https://trusted-override.test"}
	resolved, err := registry.ResolveFrozenPlatformEmbeddingAt(ctx, reference, frozen, 1)
	if err != nil || resolved.RawBaseURL != frozen.BaseURL {
		t.Fatalf("existing trusted override rejected: %v", err)
	}
	if _, err = registry.BootstrapBuiltinEmbedding(ctx, BuiltinEmbeddingConfig{BaseURL: "https://builtin.test", APIKey: "builtin-key"}); err != nil {
		t.Fatal(err)
	}
	registry.builtinMu.Lock()
	registry.builtinBaseURL = ""
	registry.builtinMu.Unlock()
	_, err = registry.ResolveFrozenPlatformEmbeddingAt(ctx, ModelRef{GatewayID: builtinEmbeddingGatewayID, Model: builtinEmbeddingModelID}, Model{ModelID: builtinEmbeddingModelID, EmbeddingDimension: builtinEmbeddingDimension, BaseURL: "https://builtin.test"}, 1)
	if !errors.Is(err, ErrSecretUnavailable) {
		t.Fatal("disabled builtin frozen model resolved")
	}
}
