package llmgateway

import (
	"errors"
	"reflect"
	"testing"
)

func TestEmbeddingBuiltinOptionsAndMutationBoundary(t *testing.T) {
	registry := embeddingTestRegistry(t, "file")
	ctx := embeddingAdmin(t)
	options, err := registry.EmbeddingOptions(ctx)
	if err != nil || options.Builtin.Available || options.Builtin.UnavailableReason != "not_configured" || options.Custom.GatewayID == "" {
		t.Fatalf("empty options: %#v %v", options, err)
	}
	custom := embeddingGatewayAt("https://custom.test")
	custom.ID = builtinEmbeddingGatewayID
	custom, err = registry.SaveEmbedding(ctx, SaveRequest{Gateway: custom})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetEmbeddingPlatform(ctx, SetPlatformCredentialRequest{GatewayID: custom.ID, APIKey: "custom-secret"}); err != nil {
		t.Fatal(err)
	}
	before, err := registry.repository.GetPlatformCredential(ctx, custom.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.BootstrapBuiltinEmbedding(ctx, BuiltinEmbeddingConfig{BaseURL: "https://builtin.test", APIKey: "builtin-secret"}); err != nil {
		t.Fatal(err)
	}
	options, err = registry.EmbeddingOptions(ctx)
	if err != nil || !options.Builtin.Available || len(options.Builtin.Models) != 1 || options.Builtin.GatewayID == custom.ID || options.Custom.GatewayID != custom.ID {
		t.Fatalf("dual source options: %#v %v", options, err)
	}
	after, err := registry.repository.GetPlatformCredential(ctx, custom.ID, 0)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("bootstrap overwrote custom credential")
	}
	builtin, err := registry.GetEmbeddingAdmin(ctx, options.Builtin.GatewayID)
	if err != nil {
		t.Fatal(err)
	}
	assertBuiltinImmutable(t, registry, builtin)
	builtin.Source = GatewaySourceCustom
	if _, err = registry.SaveEmbedding(ctx, SaveRequest{Gateway: builtin, ExpectedRevision: builtin.Revision}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("forged source overwrote builtin: %v", err)
	}
	registry.builtinMu.Lock()
	registry.builtinBaseURL = ""
	registry.builtinMu.Unlock()
	if _, resolveErr := registry.ResolvePlatformEmbeddingAt(ctx, ModelRef{GatewayID: builtin.ID, Model: builtinEmbeddingModelID}, 0); !errors.Is(resolveErr, ErrSecretUnavailable) {
		t.Fatal("removed deployment still resolves builtin")
	}
	registry.builtinMu.Lock()
	registry.builtinBaseURL = "https://changed-deployment.test"
	registry.builtinMu.Unlock()
	if _, resolveErr := registry.ResolvePlatformEmbeddingAt(ctx, ModelRef{GatewayID: builtin.ID, Model: builtinEmbeddingModelID}, 0); !errors.Is(resolveErr, ErrSecretUnavailable) {
		t.Fatal("changed deployment still resolves old builtin")
	}
	registry.builtinMu.Lock()
	registry.builtinBaseURL = ""
	registry.builtinMu.Unlock()
	options, err = registry.EmbeddingOptions(ctx)
	if err != nil || options.Builtin.UnavailableReason != "not_configured" {
		t.Fatal("removed deployment remained available")
	}
}
func assertBuiltinImmutable(t *testing.T, registry *Registry, builtin Gateway) {
	t.Helper()
	ctx := embeddingAdmin(t)
	if _, err := registry.SaveEmbeddingConnection(ctx, SaveEmbeddingConnectionRequest{Gateway: builtin, ExpectedRevision: builtin.Revision}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("builtin atomic save: %v", err)
	}
	if _, err := registry.SetEmbeddingPlatform(ctx, SetPlatformCredentialRequest{GatewayID: builtin.ID, APIKey: "new-secret", ExpectedRevision: 1}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("builtin rotation: %v", err)
	}
	if _, err := registry.DeleteEmbeddingPlatform(ctx, DeletePlatformCredentialRequest{GatewayID: builtin.ID, ExpectedRevision: 1}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("builtin delete: %v", err)
	}
	if _, err := registry.ProbeEmbedding(ctx, ProbeEmbeddingRequest{GatewayID: builtin.ID, BaseURL: builtin.BaseURL, ModelID: builtinEmbeddingModelID, HeaderKey: "X-Key", HeaderValue: "override"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("builtin override probe: %v", err)
	}
}
func TestEmbeddingLegacySeedClaimPreservesRevisions(t *testing.T) {
	for _, backend := range []string{"file", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			registry := embeddingTestRegistry(t, backend)
			ctx := embeddingAdmin(t)
			legacy := Gateway{ID: "historical-seed", Name: "Legacy", BaseURL: "https://builtin.test", Models: map[string]Model{builtinEmbeddingModelID: {ProviderID: "builtin", ModelID: builtinEmbeddingModelID, EmbeddingDimension: builtinEmbeddingDimension}}}
			saved, err := registry.SaveEmbedding(ctx, SaveRequest{Gateway: legacy})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = registry.SetEmbeddingPlatform(ctx, SetPlatformCredentialRequest{GatewayID: saved.ID, APIKey: "historical-secret"}); err != nil {
				t.Fatal(err)
			}
			before, _ := registry.repository.GetPlatformCredential(ctx, saved.ID, 0)
			created, err := registry.BootstrapBuiltinEmbedding(ctx, BuiltinEmbeddingConfig{BaseURL: legacy.BaseURL, APIKey: "current-deploy-secret"})
			if err != nil || created {
				t.Fatalf("claim seed: created=%v err=%v", created, err)
			}
			claimed, err := registry.GetEmbeddingAdmin(ctx, saved.ID)
			if err != nil || claimed.Source != GatewaySourceBuiltin || claimed.Revision != saved.Revision {
				t.Fatal("legacy seed was not claimed intact")
			}
			after, _ := registry.repository.GetPlatformCredential(ctx, saved.ID, 0)
			if !reflect.DeepEqual(before, after) {
				t.Fatal("legacy ciphertext changed")
			}
			if _, err = registry.SaveEmbedding(ctx, SaveRequest{Gateway: embeddingGatewayAt("https://custom.test")}); err != nil {
				t.Fatal(err)
			}
			if postgres, ok := registry.repository.(*PostgresRepository); ok {
				if err = postgres.Migrate(ctx); err != nil {
					t.Fatalf("dual source migration replay: %v", err)
				}
			}
		})
	}
}
func TestEmbeddingOptionsUnavailableCredentialAndPermissions(t *testing.T) {
	registry := embeddingTestRegistry(t, "file")
	ctx := embeddingAdmin(t)
	if _, err := registry.BootstrapBuiltinEmbedding(ctx, BuiltinEmbeddingConfig{BaseURL: "https://builtin.test", APIKey: "secret"}); err != nil {
		t.Fatal(err)
	}
	file := registry.repository.(*FileRepository)
	file.mu.Lock()
	credential := file.platformCredentials[builtinEmbeddingGatewayID][0]
	credential.WrappedDEK = "unavailable"
	file.platformCredentials[builtinEmbeddingGatewayID][0] = credential
	file.mu.Unlock()
	options, err := registry.EmbeddingOptions(ctx)
	if err != nil || options.Builtin.Available || options.Builtin.UnavailableReason != "credential_unavailable" {
		t.Fatalf("unavailable credential options: %#v %v", options, err)
	}
	if _, err = registry.EmbeddingOptions(t.Context()); !errors.Is(err, ErrForbidden) {
		t.Fatal("anonymous options allowed")
	}
}

func TestResolveBuiltinEmbeddingWithoutAdminContext(t *testing.T) {
	registry := embeddingTestRegistry(t, "file")
	if _, err := registry.ResolveBuiltinEmbedding(t.Context()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unconfigured builtin=%v", err)
	}
	if _, err := registry.BootstrapBuiltinEmbedding(t.Context(), BuiltinEmbeddingConfig{BaseURL: "https://builtin.test", APIKey: "builtin-secret"}); err != nil {
		t.Fatal(err)
	}
	resolved, err := registry.ResolveBuiltinEmbedding(t.Context())
	if err != nil || resolved.ModelID != builtinEmbeddingModelID || resolved.Dimension != builtinEmbeddingDimension || resolved.AuthHeaderKey != "Authorization" || resolved.AuthHeaderValue != "Bearer builtin-secret" {
		t.Fatalf("resolved=%+v err=%v", resolved, err)
	}
}
