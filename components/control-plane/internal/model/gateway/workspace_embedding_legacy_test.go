package llmgateway

import (
	"context"
	"errors"
	"reflect"
	"testing"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// seedLegacyWorkspaceEmbedding 构造升级前的持久凭据，不重新开放生产配置入口。
func seedLegacyWorkspaceEmbedding(t *testing.T, registry *Registry, workspaceID, gatewayID, secret string, expected uint64) {
	t.Helper()
	revision := expected + 1
	ciphertext, wrapped, err := registry.encryptBound(t.Context(), gatewayID, secret, workspaceCredentialAAD(workspaceID, gatewayID, revision))
	if err != nil {
		t.Fatal(err)
	}
	_, err = registry.repository.SaveWorkspaceCredential(t.Context(), encryptedWorkspaceCredential{
		WorkspaceID: workspaceID, GatewayID: gatewayID, Ciphertext: ciphertext, WrappedDEK: wrapped,
		KeyVersion: registry.keys.Version(), Configured: true, Revision: revision, UpdatedAt: registry.now().UTC(),
	}, expected)
	if err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceLLMCredentialsCannotManageLegacyEmbedding(t *testing.T) {
	for _, backend := range []string{"file", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			registry, workspaceID := fileRegistry(t), frozenWorkspace
			if backend == "postgres" {
				registry, workspaceID = postgresRegistry(t), postgresWorkspaces[0]
			}
			testLegacyWorkspaceEmbeddingBoundary(t, registry, workspaceID)
		})
	}
}

func testLegacyWorkspaceEmbeddingBoundary(t *testing.T, registry *Registry, workspaceID string) {
	t.Helper()
	platform := embeddingAdmin(t)
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "workspace-admin", Memberships: []identity.Membership{{WorkspaceID: workspaceID, Role: identity.WorkspaceAdmin}}})
	gateway := Gateway{ID: "embedding", Name: "Embedding", BaseURL: "https://embedding.example/v1", Models: map[string]Model{"vector": {ProviderID: "openai", ModelID: "vector", EmbeddingDimension: 4}}}
	if _, err := registry.SaveEmbedding(platform, SaveRequest{Gateway: gateway}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SetEmbeddingPlatform(platform, SetPlatformCredentialRequest{GatewayID: gateway.ID, APIKey: "platform-fixture"}); err != nil {
		t.Fatal(err)
	}
	seedLegacyWorkspaceEmbedding(t, registry, workspaceID, gateway.ID, "legacy-fixture", 0)
	seedLegacyWorkspaceEmbedding(t, registry, workspaceID, gateway.ID, "newer-fixture", 1)
	before, err := registry.repository.GetWorkspaceCredential(t.Context(), workspaceID, gateway.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	assertWorkspaceLLMRejectsEmbedding(t, registry, admin, workspaceID, gateway.ID)
	after, err := registry.repository.GetWorkspaceCredential(t.Context(), workspaceID, gateway.ID, 1)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("retired workspace configuration changed legacy ciphertext or revision")
	}
	reference := ModelRef{GatewayID: gateway.ID, Model: "vector"}
	resolved, err := registry.ResolveWorkspaceEmbeddingAt(t.Context(), workspaceID, reference, 1)
	if err != nil || resolved.Secret != "legacy-fixture" || resolved.CredentialRevision != 1 || resolved.CredentialSource != CredentialSourceWorkspace {
		t.Fatal("legacy binding no longer resolves its original credential", err)
	}
	if _, err := registry.repository.DeleteWorkspaceCredential(t.Context(), workspaceID, gateway.ID, 2, registry.now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.ResolveWorkspaceEmbeddingAt(t.Context(), workspaceID, reference, 1); !errors.Is(err, ErrSecretUnavailable) {
		t.Fatal("revoked legacy binding fell back to platform", err)
	}
}

func assertWorkspaceLLMRejectsEmbedding(t *testing.T, registry *Registry, admin context.Context, workspaceID, gatewayID string) {
	t.Helper()
	for _, operation := range []func(context.Context) error{
		func(ctx context.Context) error {
			_, err := registry.SetWorkspace(ctx, SetWorkspaceCredentialRequest{WorkspaceID: workspaceID, GatewayID: gatewayID, APIKey: "replacement", ExpectedRevision: 2})
			return err
		},
		func(ctx context.Context) error {
			_, err := registry.StatusWorkspace(ctx, workspaceID, gatewayID)
			return err
		},
		func(ctx context.Context) error {
			_, err := registry.DeleteWorkspace(ctx, DeleteWorkspaceCredentialRequest{WorkspaceID: workspaceID, GatewayID: gatewayID, ExpectedRevision: 2})
			return err
		},
	} {
		if err := operation(admin); !errors.Is(err, ErrNotFound) {
			t.Fatalf("LLM credential operation accepted embedding: %v", err)
		}
	}
}
